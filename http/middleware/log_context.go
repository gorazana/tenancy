package middleware

import "github.com/gorazana/tenancy/usecases"

// LogContextKeys prevents tenant records being attached to framework logs.
func LogContextKeys() []any { return usecases.EnteredKeys() }
