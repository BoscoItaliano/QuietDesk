package auth

import (
	"errors"
	"net/http"

	"quietdesk/account/wire"
	"quietdesk/server/internal/httpx"
)

type Failure struct {
	Response wire.ErrorResponse
}

func (f Failure) Error() string { return string(f.Response.Error.Code) }

func Reject(code wire.ErrorCode, message string) error {
	return Failure{wire.ErrorResponse{Error: wire.APIError{Code: code, Message: message}}}
}

func Limited(seconds int) error {
	return Failure{wire.ErrorResponse{Error: wire.APIError{
		Code: wire.CodeRateLimited, Message: "操作过于频繁，请稍后再试", RetryAfter: seconds,
	}}}
}

func Reply(w http.ResponseWriter, err error) bool {
	var failure Failure
	if errors.As(err, &failure) {
		httpx.Failure(w, failure.Response)
		return true
	}
	return false
}
