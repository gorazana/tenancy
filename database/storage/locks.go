package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/goravel/framework/contracts/config"
	"github.com/goravel/framework/contracts/database/orm"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/tenancy/domain"
)

const lockPollInterval = 20 * time.Millisecond

// readerPollLimit caps the back-off of an outermost shared acquisition that
// waits for an exclusive holder (PERF-F11); it polls without a session.
const readerPollLimit = 160 * time.Millisecond

// Default PostgreSQL advisory-lock limits (PERF-004, budget lowered from 50 by
// PERF-F1; background budget and shared wait PERF-F11).
// TENANT_LOCK_CONNECTIONS, TENANT_LOCK_BACKGROUND_CONNECTIONS, TENANT_LOCK_WAIT
// and TENANT_LOCK_SHARED_WAIT override them through tenancy.lock_connections,
// tenancy.lock_background_connections, tenancy.lock_wait_seconds and
// tenancy.lock_shared_wait_seconds.
const (
	DefaultLockConnections           = 20
	DefaultLockBackgroundConnections = 5
	DefaultLockWait                  = 10 * time.Second
	DefaultLockSharedWait            = 3 * time.Second
)

// LockLimits bounds the PostgreSQL advisory-lock sessions of one process and
// how long a web request waits for a tenant held exclusively.
type LockLimits struct {
	// Connections caps the advisory sessions of web requests. Each outermost
	// lock holder owns one session; locks nested under it reuse that session.
	// SQLite file locks hold no connection and ignore it.
	Connections int
	// Background caps the advisory sessions of everything else (job workers,
	// the scheduler, the outbox relay, console commands), so background work
	// cannot drain the web budget (PERF-F11). The advisory pool's open
	// connections are Connections + Background. SQLite ignores it.
	Background int
	// Wait bounds how long an outermost acquisition waits for a free session
	// before failing with domain.ErrLockCapacity.
	Wait time.Duration
	// SharedWait bounds how long an outermost shared acquisition of a web
	// request waits while the key is held, or wanted, exclusively, before
	// failing with domain.ErrBusy (503 with Retry-After). It polls without
	// holding a session or a budget slot. Background work waits until its
	// context ends, also without a session. PostgreSQL and SQLite.
	SharedWait time.Duration
}

func (l LockLimits) normalized() LockLimits {
	if l.Connections <= 0 {
		l.Connections = DefaultLockConnections
	}
	if l.Background <= 0 {
		l.Background = DefaultLockBackgroundConnections
	}
	if l.Wait <= 0 {
		l.Wait = DefaultLockWait
	}
	if l.SharedWait <= 0 {
		l.SharedWait = DefaultLockSharedWait
	}
	return l
}

// Locks coordinates tenant callbacks and storage transfers across app processes.
// SQLite processes must use the same directory on a filesystem supporting flock.
// PostgreSQL locks use a dedicated session for their entire lifetime. The
// number of sessions is bounded by an admission budget (PERF-004): an outermost
// holder waits for a free session, and every lock it nests through the context
// Acquire returned reuses its session without waiting, so a full budget cannot
// deadlock nested locks.
//
// Writer intent (PERF-F11): an outermost exclusive acquisition that finds its
// key in use first takes the key's intent lock, then waits for the key. An
// outermost shared acquisition checks the intent in the same step as taking
// the key, so new readers queue behind a waiting writer and steady shared
// traffic cannot starve a transfer. Nested acquisitions skip the intent: they
// may already hold locks a writer waits for, and an outermost one holds none,
// so the intent adds no wait cycle.
type Locks struct {
	database   *sql.DB
	admission  *lockAdmission
	advisory   *postgresAdvisoryPool
	directory  string
	namespace  string
	sharedWait time.Duration // zero means DefaultLockSharedWait
}

// Advisory sessions must not occupy the landlord's bounded query pool: every
// tenant callback needs to query membership and metadata while holding its lock.
// Share one separate pool and one admission budget across Locks instances
// wrapping the same landlord; the first instance's limits apply.
var postgresAdvisoryPools sync.Map // map[*sql.DB]*postgresAdvisoryPool

type postgresAdvisoryPool struct {
	landlord       *sql.DB
	initialization chan struct{}
	pool           *sql.DB
	admission      *lockAdmission
	// open replaces openFromLandlord in tests; nil means the default. get
	// sizes whatever it returns with configureAdvisoryPool.
	open func(context.Context) (*sql.DB, error)
}

// lockAdmission holds two FIFO counting semaphores of advisory sessions: one
// for web requests and one for background work (PERF-F11).
type lockAdmission struct {
	web        chan struct{}
	background chan struct{}
	wait       time.Duration
}

func newLockAdmission(limits LockLimits) *lockAdmission {
	limits = limits.normalized()
	return &lockAdmission{web: make(chan struct{}, limits.Connections), background: make(chan struct{}, limits.Background), wait: limits.Wait}
}

// sessions is the advisory pool size: both budgets.
func (a *lockAdmission) sessions() int { return cap(a.web) + cap(a.background) }

// webRequest reports whether ctx belongs to a web request: core/http's
// Correlation installs the request's failure state (PERF-F2); jobs, the
// scheduler and console commands have none.
func webRequest(ctx context.Context) bool { return coredatabase.FailuresFrom(ctx) != nil }

func (a *lockAdmission) admit(ctx context.Context) (func(), error) {
	if a == nil {
		return func() {}, nil
	}
	slots, budget := a.background, "background"
	if webRequest(ctx) {
		slots, budget = a.web, "web"
	}
	free := func() { <-slots }
	select {
	case slots <- struct{}{}:
		return free, nil
	default:
	}
	timer := time.NewTimer(a.wait)
	defer timer.Stop()
	select {
	case slots <- struct{}{}:
		return free, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, fmt.Errorf("%w: all %d %s PostgreSQL lock sessions stayed in use for %s", domain.ErrLockCapacity, cap(slots), budget, a.wait)
	}
}

// LockLimitsFrom reads tenancy.lock_connections,
// tenancy.lock_background_connections, tenancy.lock_wait_seconds and
// tenancy.lock_shared_wait_seconds.
func LockLimitsFrom(cfg config.Config) LockLimits {
	return LockLimits{
		Connections: cfg.GetInt("tenancy.lock_connections", DefaultLockConnections),
		Background:  cfg.GetInt("tenancy.lock_background_connections", DefaultLockBackgroundConnections),
		Wait:        time.Duration(cfg.GetInt("tenancy.lock_wait_seconds", int(DefaultLockWait/time.Second))) * time.Second,
		SharedWait:  time.Duration(cfg.GetInt("tenancy.lock_shared_wait_seconds", int(DefaultLockSharedWait/time.Second))) * time.Second,
	}.normalized()
}

// readerWait is the bounded back-off of an outermost shared acquisition.
type readerWait struct {
	deadline time.Time // zero: until the context ends (background work)
	delay    time.Duration
	limit    time.Duration
}

func (l *Locks) readerWait(ctx context.Context) *readerWait {
	w := &readerWait{delay: lockPollInterval}
	if webRequest(ctx) {
		w.limit = l.sharedWait
		if w.limit <= 0 {
			w.limit = DefaultLockSharedWait
		}
		w.deadline = time.Now().Add(w.limit)
	}
	return w
}

// wait sleeps before the next attempt, or fails with domain.ErrBusy once a
// web request's bound has passed.
func (w *readerWait) wait(ctx context.Context) error {
	delay := w.delay
	if !w.deadline.IsZero() {
		left := time.Until(w.deadline)
		if left <= 0 {
			return fmt.Errorf("%w: the tenant lock stayed exclusive for %s", domain.ErrBusy, w.limit)
		}
		delay = min(delay, left)
	}
	w.delay = min(w.delay*2, readerPollLimit)
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func NewLocks(landlord orm.Orm, directory string, limits LockLimits) (*Locks, error) {
	if landlord == nil {
		return nil, errors.New("tenant locks require a landlord connection")
	}
	config := landlord.Config()
	switch config.Driver {
	case "PostgreSQL":
		database, err := landlord.DB()
		if err != nil {
			return nil, fmt.Errorf("open landlord locks connection: %w", err)
		}
		if database == nil {
			return nil, errors.New("tenant locks require a landlord database pool")
		}
		shared, _ := postgresAdvisoryPools.LoadOrStore(database, &postgresAdvisoryPool{landlord: database, initialization: make(chan struct{}, 1), admission: newLockAdmission(limits)})
		advisory := shared.(*postgresAdvisoryPool)
		return &Locks{advisory: advisory, admission: advisory.admission, sharedWait: limits.normalized().SharedWait}, nil
	case "SQLite":
		if strings.TrimSpace(directory) == "" {
			return nil, errors.New("SQLite tenant locks require a lock directory")
		}
		identity, err := sqliteLockIdentity(landlord, config.Database)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(directory, 0700); err != nil {
			return nil, fmt.Errorf("create tenant lock directory: %w", err)
		}
		if err := os.Chmod(directory, 0700); err != nil {
			return nil, fmt.Errorf("secure tenant lock directory: %w", err)
		}
		return &Locks{directory: directory, namespace: identity, sharedWait: limits.normalized().SharedWait}, nil
	default:
		return nil, fmt.Errorf("tenant locks do not support database driver %q", config.Driver)
	}
}

// Acquire holds a shared lock for normal work or an exclusive lock for transfer.
// Callers must defer release through the entire operation, including its writes,
// and pass the returned context to that work so nested locks share the owner's
// PostgreSQL session. Cancellation stops waiting; it does not release an already
// acquired lock while its callback might still be running. Release is safe to
// call more than once.
//
// The returned context also records the keys its call chain holds. A request
// made through it for one of those keys that could only wait on the chain's
// own hold (exclusive over a held key, or anything over a key held
// exclusively) fails at once with domain.ErrLockUpgrade instead of polling
// until its context ends. Concurrent callers that share an owner's context
// still wait for each other's holds on other keys as before.
func (l *Locks) Acquire(ctx context.Context, key string, exclusive bool) (context.Context, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if key == "" {
		return nil, nil, errors.New("tenant lock key must not be empty")
	}
	parent, _ := ctx.Value(heldLocksKey{}).(*heldLock)
	for held := parent; held != nil; held = held.parent {
		if held.key == key && (exclusive || held.exclusive) {
			return nil, nil, fmt.Errorf("%w: %q is held by the caller (exclusive=%v); upgrading or re-entering it would wait on itself", domain.ErrLockUpgrade, key, held.exclusive)
		}
	}
	owned, release, err := l.acquire(ctx, key, exclusive, parent == nil)
	if err != nil {
		return nil, nil, err
	}
	return context.WithValue(owned, heldLocksKey{}, &heldLock{key: key, exclusive: exclusive, parent: parent}), release, nil
}

// heldLock is one entry of the chain of keys held by a caller's context.
type heldLock struct {
	key       string
	exclusive bool
	parent    *heldLock
}

type heldLocksKey struct{}

func (l *Locks) acquire(ctx context.Context, key string, exclusive, outermost bool) (context.Context, func(), error) {
	pool := l.database
	if l.advisory != nil {
		var err error
		pool, err = l.advisory.get(ctx)
		if err != nil {
			return nil, nil, err
		}
	}
	if pool == nil {
		release, err := l.acquireFile(ctx, key, exclusive, outermost)
		if err != nil {
			return nil, nil, err
		}
		return ctx, release, nil
	}
	return l.acquirePostgres(ctx, pool, key, exclusive)
}

func (p *postgresAdvisoryPool) get(ctx context.Context) (*sql.DB, error) {
	select {
	case p.initialization <- struct{}{}:
		defer func() { <-p.initialization }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if p.pool != nil {
		return p.pool, nil
	}
	open := p.open
	if open == nil {
		open = p.openFromLandlord
	}
	pool, err := open(ctx)
	if err != nil {
		return nil, err
	}
	configureAdvisoryPool(pool, p.admission.sessions())
	p.pool = pool
	return pool, nil
}

// openFromLandlord opens the advisory-lock pool from the landlord's pgx
// configuration.
func (p *postgresAdvisoryPool) openFromLandlord(ctx context.Context) (*sql.DB, error) {
	// Copy the actual native driver's parsed configuration, including socket,
	// TLS and authentication settings. Do not reconstruct or print a DSN.
	lease, err := p.landlord.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("initialize PostgreSQL tenant lock pool: %w", err)
	}
	var configuration *pgx.ConnConfig
	err = lease.Raw(func(raw any) error {
		connection, ok := raw.(*stdlib.Conn)
		if !ok {
			return errors.New("PostgreSQL tenant locks require the native pgx driver")
		}
		configuration = connection.Conn().Config()
		return nil
	})
	_ = lease.Close()
	if err != nil {
		return nil, fmt.Errorf("initialize PostgreSQL tenant lock pool: %w", err)
	}
	return stdlib.OpenDB(*configuration), nil
}

// Advisory-lock pool connection ages (PERF-F1).
const (
	lockIdleTime = 5 * time.Minute
	lockLifetime = 30 * time.Minute
)

// configureAdvisoryPool sizes the advisory-lock pool. The admission budget,
// not database/sql, decides who may open a session: nested locks reuse their
// owner's session, so the pool never needs more connections than the budget
// and never makes a nested lock wait. Idle equals the budget (PERF-F1), so
// released sessions are reused instead of being closed and reopened whenever
// more than a couple of holders overlap; they still drain after lockIdleTime.
func configureAdvisoryPool(pool poolSetter, budget int) {
	pool.SetMaxOpenConns(budget)
	pool.SetMaxIdleConns(budget)
	pool.SetConnMaxIdleTime(lockIdleTime)
	pool.SetConnMaxLifetime(lockLifetime)
}

// lockFile opens (creating) one lock file of this landlord's namespace.
func (l *Locks) lockFile(scope, key string) (*os.File, error) {
	digest := sha256.Sum256([]byte(scope + l.namespace + "\x00" + key))
	suffix := ".lock"
	if scope == fileIntentScope {
		suffix = ".intent"
	}
	name := filepath.Join(l.directory, hex.EncodeToString(digest[:])+suffix)
	// Never follow a lock-file symlink, even if a previous file was replaced.
	file, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR|openNoFollow, 0600)
	if err != nil {
		return nil, fmt.Errorf("open tenant lock: %w", err)
	}
	if err := file.Chmod(0600); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("secure tenant lock: %w", err)
	}
	return file, nil
}

const (
	fileLockScope   = "tenancy-lock:v1:"
	fileIntentScope = "tenancy-lock-intent:v1:"
)

func fileRelease(file *os.File) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			unlockFile(file)
			_ = file.Close()
		})
	}
}

// acquireFile takes a flock on the key's file. An outermost shared
// acquisition first checks the key's intent file (a waiting writer holds it
// exclusively) and waits with readerWait; an outermost exclusive one that
// finds the key in use takes the intent before waiting for the key
// (PERF-F11, the same rules as PostgreSQL).
func (l *Locks) acquireFile(ctx context.Context, key string, exclusive, outermost bool) (func(), error) {
	file, err := l.lockFile(fileLockScope, key)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (func(), error) {
		_ = file.Close()
		return nil, err
	}
	operation := lockShared
	if exclusive {
		operation = lockExclusive
	}
	var intent *os.File
	defer func() {
		if intent != nil {
			fileRelease(intent)()
		}
	}()
	var reader *readerWait
	if outermost && !exclusive {
		reader = l.readerWait(ctx)
	}
	for {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		free := true
		if reader != nil {
			// A writer waiting for this key holds its intent exclusively.
			if free, err = l.intentFree(key); err != nil {
				return fail(err)
			}
		}
		if free {
			acquired, err := tryFlock(file, operation)
			if err != nil {
				return fail(err)
			}
			if acquired {
				release := fileRelease(file)
				if err := ctx.Err(); err != nil {
					release()
					return nil, err
				}
				return release, nil
			}
		}
		switch {
		case reader != nil:
			if err := reader.wait(ctx); err != nil {
				return fail(err)
			}
			continue
		case outermost && exclusive && intent == nil:
			// Contended: announce the writer, then wait for the key.
			if intent, err = l.lockFile(fileIntentScope, key); err != nil {
				return fail(err)
			}
			for {
				acquired, err := tryFlock(intent, lockExclusive)
				if err != nil {
					return fail(err)
				}
				if acquired {
					break
				}
				if err := waitForLock(ctx); err != nil {
					return fail(err)
				}
			}
			continue
		}
		if err := waitForLock(ctx); err != nil {
			return fail(err)
		}
	}
}

// intentFree reports whether no writer waits for key: its intent file can be
// locked shared. The check lock is released at once.
func (l *Locks) intentFree(key string) (bool, error) {
	intent, err := l.lockFile(fileIntentScope, key)
	if err != nil {
		return false, err
	}
	defer func() { _ = intent.Close() }()
	free, err := tryFlock(intent, lockShared)
	if free {
		unlockFile(intent)
	}
	return free, err
}

// lockSession is one dedicated PostgreSQL session shared by an outermost lock
// holder and every lock nested under it. PostgreSQL never makes a session
// conflict with itself, so the session tracks its own holds and keeps the same
// shared/exclusive rules between the owner's concurrent callers in process.
type lockSession struct {
	pool       *sql.DB
	connection *sql.Conn
	free       func()

	mu     sync.Mutex
	holds  map[int64]*lockHold
	refs   int // holds plus acquisitions in progress
	broken bool
	closed bool
}

type lockHold struct {
	shared    int
	exclusive bool
}

type lockSessionKey struct{}

// nestedQueryTimeout bounds a nested lock query, which ignores caller
// cancellation so a lost reply cannot leave an unknown lock on a shared session.
const nestedQueryTimeout = 5 * time.Second

func advisoryID(scope, key string) int64 {
	digest := sha256.Sum256([]byte(scope + key))
	return int64(binary.BigEndian.Uint64(digest[:8]))
}

// readerGuardedLock takes a key shared only while no writer holds its intent.
// The intent is tested with a transaction-level shared lock, which the
// implicit transaction of this single statement releases at once; CASE
// evaluates the test first (PERF-F11).
const readerGuardedLock = "SELECT CASE WHEN pg_try_advisory_xact_lock_shared($1) THEN pg_try_advisory_lock_shared($2) ELSE false END"

func (l *Locks) acquirePostgres(ctx context.Context, pool *sql.DB, key string, exclusive bool) (context.Context, func(), error) {
	lockID := advisoryID("tenancy-lock:v1:", key)
	if session, ok := ctx.Value(lockSessionKey{}).(*lockSession); ok && session.pool == pool {
		joined, err := session.join()
		if err != nil {
			return nil, nil, err
		}
		if joined {
			release, err := session.lock(ctx, lockID, exclusive, false)
			if err != nil {
				return nil, nil, err
			}
			return ctx, release, nil
		}
	}
	intentID := advisoryID("tenancy-lock-intent:v1:", key)
	if exclusive {
		return l.acquirePostgresWriter(ctx, pool, lockID, intentID)
	}
	return l.acquirePostgresReader(ctx, pool, lockID, intentID)
}

// newSession admits an outermost holder and opens its dedicated session.
func (l *Locks) newSession(ctx context.Context, pool *sql.DB) (*lockSession, error) {
	free, err := l.admission.admit(ctx)
	if err != nil {
		return nil, err
	}
	connection, err := pool.Conn(ctx)
	if err != nil {
		free()
		return nil, fmt.Errorf("open tenant lock connection: %w", err)
	}
	return &lockSession{pool: pool, connection: connection, free: free, holds: map[int64]*lockHold{}, refs: 1}, nil
}

// acquirePostgresReader takes an outermost shared lock. While the key is held
// or wanted exclusively it waits without a session or budget slot, so a
// tenant being moved cannot drain the budget for every other tenant; a web
// request gives up after SharedWait with domain.ErrBusy (PERF-F11).
func (l *Locks) acquirePostgresReader(ctx context.Context, pool *sql.DB, lockID, intentID int64) (context.Context, func(), error) {
	wait := l.readerWait(ctx)
	for {
		session, err := l.newSession(ctx, pool)
		if err != nil {
			return nil, nil, err
		}
		release, acquired, err := session.try(ctx, lockID, false, true, intentID)
		if err != nil {
			return nil, nil, err
		}
		if acquired {
			return context.WithValue(ctx, lockSessionKey{}, session), release, nil
		}
		session.drop() // holds nothing: back to the pool, slot freed
		if err := wait.wait(ctx); err != nil {
			return nil, nil, err
		}
	}
}

// acquirePostgresWriter takes an outermost exclusive lock. When the key is in
// use it first takes the key's intent, so new outermost readers queue behind
// it, then waits for the key and gives the intent back.
func (l *Locks) acquirePostgresWriter(ctx context.Context, pool *sql.DB, lockID, intentID int64) (context.Context, func(), error) {
	session, err := l.newSession(ctx, pool)
	if err != nil {
		return nil, nil, err
	}
	release, acquired, err := session.try(ctx, lockID, true, true, 0)
	if err != nil {
		return nil, nil, err
	}
	if !acquired {
		// The intent holds its own reference, so the session (and its
		// server-side intent) stays until the intent is released.
		if _, err := session.join(); err != nil {
			session.drop()
			return nil, nil, err
		}
		announced, err := session.lock(ctx, intentID, true, true)
		if err != nil {
			session.drop()
			return nil, nil, err
		}
		release, err = session.lock(ctx, lockID, true, true)
		announced()
		if err != nil {
			return nil, nil, err
		}
	}
	return context.WithValue(ctx, lockSessionKey{}, session), release, nil
}

// join reserves the session for a nested acquisition. It reports false when the
// owner has already released everything, so the caller becomes a new owner.
func (s *lockSession) join() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false, nil
	}
	if s.broken {
		return false, errors.New("acquire tenant lock: the owner's lock session failed")
	}
	s.refs++
	return true, nil
}

// lock waits until the lock is free in process and on the server. The caller
// has reserved one reference, which a failure gives back.
func (s *lockSession) lock(ctx context.Context, lockID int64, exclusive, root bool) (func(), error) {
	for {
		release, acquired, err := s.try(ctx, lockID, exclusive, root, 0)
		if err != nil {
			return nil, err
		}
		if acquired {
			return release, nil
		}
		if err := waitForLock(ctx); err != nil {
			s.drop()
			return nil, err
		}
	}
}

// try makes one attempt. Not acquired keeps the caller's reference; an error
// gives it back. A non-zero intentID takes a shared lock only while no writer
// holds that intent (readerGuardedLock).
func (s *lockSession) try(ctx context.Context, lockID int64, exclusive, root bool, intentID int64) (func(), bool, error) {
	acquire, unlock := "pg_try_advisory_lock_shared", "pg_advisory_unlock_shared"
	if exclusive {
		acquire, unlock = "pg_try_advisory_lock", "pg_advisory_unlock"
	}
	query, args := "SELECT "+acquire+"($1)", []any{lockID}
	if intentID != 0 && !exclusive {
		query, args = readerGuardedLock, []any{intentID, lockID}
	}
	s.mu.Lock()
	if s.broken {
		s.mu.Unlock()
		s.drop()
		return nil, false, errors.New("acquire tenant lock: the owner's lock session failed")
	}
	hold := s.holds[lockID]
	if hold != nil && (hold.exclusive || (exclusive && hold.shared > 0)) {
		s.mu.Unlock()
		return nil, false, nil
	}
	queryContext, cancel := ctx, func() {}
	if !root {
		queryContext, cancel = context.WithTimeout(context.WithoutCancel(ctx), nestedQueryTimeout)
	}
	acquired := false
	err := s.connection.QueryRowContext(queryContext, query, args...).Scan(&acquired)
	cancel()
	if err != nil {
		// A canceled query may have acquired the server lock before its
		// reply was lost. The session is discarded once nothing uses it.
		s.broken = true
		s.mu.Unlock()
		s.drop()
		return nil, false, fmt.Errorf("acquire tenant lock: %w", err)
	}
	if !acquired {
		s.mu.Unlock()
		return nil, false, nil
	}
	if hold == nil {
		hold = &lockHold{}
		s.holds[lockID] = hold
	}
	if exclusive {
		hold.exclusive = true
	} else {
		hold.shared++
	}
	s.mu.Unlock()
	var once sync.Once
	release := func() {
		once.Do(func() { s.unlock(lockID, exclusive, unlock) })
	}
	if err := ctx.Err(); err != nil {
		release()
		return nil, false, err
	}
	return release, true, nil
}

func (s *lockSession) unlock(lockID int64, exclusive bool, unlock string) {
	s.mu.Lock()
	if !s.broken {
		// The request may already be canceled; unlock independently.
		unlockContext, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		var unlocked bool
		if err := s.connection.QueryRowContext(unlockContext, "SELECT "+unlock+"($1)", lockID).Scan(&unlocked); err != nil || !unlocked {
			s.broken = true
		}
		cancel()
	}
	if hold := s.holds[lockID]; hold != nil {
		if exclusive {
			hold.exclusive = false
		} else if hold.shared > 0 {
			hold.shared--
		}
		if !hold.exclusive && hold.shared == 0 {
			delete(s.holds, lockID)
		}
	}
	s.mu.Unlock()
	s.drop()
}

// drop gives back one reference. The last one returns the session to the pool,
// or discards it when its lock state is unknown, and frees its admission slot.
func (s *lockSession) drop() {
	s.mu.Lock()
	s.refs--
	if s.refs > 0 || s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	broken := s.broken
	s.mu.Unlock()
	if broken {
		discardLockConnection(s.connection)
	} else {
		_ = s.connection.Close()
	}
	s.free()
}

func discardLockConnection(connection *sql.Conn) {
	// ErrBadConn tells database/sql to discard the physical session rather than
	// returning a possibly still-locked session to the pool.
	_ = connection.Raw(func(any) error { return driver.ErrBadConn })
	_ = connection.Close()
}

func waitForLock(ctx context.Context) error {
	timer := time.NewTimer(lockPollInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func sqliteLockIdentity(landlord orm.Orm, name string) (string, error) {
	if strings.HasPrefix(name, "file:") {
		parsed, err := url.Parse(name)
		if err != nil {
			return "", errors.New("invalid SQLite landlord database URI")
		}
		if parsed.Query().Get("mode") == "memory" {
			name = ":memory:"
		} else {
			name = parsed.Path
			if name == "" {
				name = parsed.Opaque
			}
		}
	}
	if name == "" || name == ":memory:" {
		pool, err := landlord.DB()
		if err != nil {
			return "", fmt.Errorf("identify SQLite landlord pool: %w", err)
		}
		if pool == nil {
			return "", errors.New("memory SQLite tenant locks require a landlord database pool")
		}
		return fmt.Sprintf("memory:%p", pool), nil
	}
	path, err := filepath.Abs(name)
	if err != nil {
		return "", fmt.Errorf("identify SQLite landlord database: %w", err)
	}
	// Canonicalize symlinks for existing databases and their parent directory.
	if canonical, err := filepath.EvalSymlinks(path); err == nil {
		return canonical, nil
	}
	if parent, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		path = filepath.Join(parent, filepath.Base(path))
	}
	return path, nil
}
