// Package apierr writes API errors in one shape for the TV API and the
// admin API:
//
//	{"error": "<English message>", "code": "<snake_case_code>"}
//
// The message is for logs and developers; clients translate the code. The
// codes are listed in codes.go and in docs/api.md.
package apierr

import (
	"encoding/json"
	"net/http"
)

// Body is the JSON body of every API error.
type Body struct {
	Message string `json:"error"`
	Code    string `json:"code"`
}

// Write writes an error response with status, a code from codes.go and an
// English message.
func Write(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(Body{Message: msg, Code: code})
}
