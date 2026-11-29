package middleware

// LogContextKeys prevents tenant records being attached to framework logs.
func LogContextKeys() []any { return []any{tenantKey{}} }
