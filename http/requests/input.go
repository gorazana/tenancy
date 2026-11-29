package requests

import (
	"encoding/json"
	"errors"
	contractshttp "github.com/goravel/framework/contracts/http"
	"io"
	"strconv"
)

type Create struct {
	Name    string `json:"name"`
	Slug    string `json:"slug"`
	OwnerID uint   `json:"owner_id,omitempty"`
}
type Select struct {
	TenantID uint `json:"tenant_id"`
}
type Domain struct {
	Host string `json:"host"`
}
type Member struct {
	UserID uint `json:"user_id"`
}
type Status struct {
	Status string `json:"status"`
}
type Transfer struct {
	Connection string `json:"connection"`
}

// Decode bounds input and rejects ambiguous payloads and unrecognized fields.
func Decode(ctx contractshttp.Context, target any) error {
	input := &io.LimitedReader{R: ctx.Request().Origin().Body, N: 65537}
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("one JSON object is required")
	}
	if input.N <= 0 {
		return errors.New("request body is too large")
	}
	return nil
}
func ID(ctx contractshttp.Context) (uint, error) {
	n, err := strconv.ParseUint(ctx.Request().Route("id"), 10, strconv.IntSize)
	if err != nil || n == 0 {
		return 0, errors.New("invalid tenant identifier")
	}
	return uint(n), nil
}
