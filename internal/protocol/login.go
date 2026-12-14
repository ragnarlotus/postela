package protocol

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"unicode/utf8"
)

// Version is the current communication revision, independent of the
// application release version. No historical revisions are accepted.
const Version int64 = 1

type LoginRequest struct {
	Email            string
	Password         string
	ProtocolVersion  int64
	SessionTransport string
	ClientID         string
}

// HTTPError is the shared HTTPS error envelope. Status is transport metadata
// and must not be included in the JSON response.
type HTTPError struct {
	Status int           `json:"-"`
	Error  HTTPErrorData `json:"error"`
}

type HTTPErrorData struct {
	Code    string `json:"code"`
	Details any    `json:"details,omitempty"`
}

func invalidLogin(fields ...string) *HTTPError {
	result := &HTTPError{
		Status: http.StatusBadRequest,
		Error: HTTPErrorData{Code: "invalid-login-request"},
	}
	if len(fields) != 0 {
		result.Error.Details = struct {
			Fields []string `json:"fields"`
		}{Fields: fields}
	}
	return result
}

// ParseLoginRequest validates a complete JSON login body before any account
// lookup or authentication. The HTTP handler must enforce the body-size
// limit and origin policy before calling it. hasOrigin denotes presence of
// the HTTP Origin header, including an empty value. No error echoes input
// credentials or arbitrary field names.
func ParseLoginRequest(body []byte, hasOrigin bool) (LoginRequest, *HTTPError) {
	if !utf8.Valid(body) {
		return LoginRequest{}, invalidLogin()
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return LoginRequest{}, invalidLogin()
	}
	fields := make(map[string]json.RawMessage, 5)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return LoginRequest{}, invalidLogin()
		}
		name, ok := key.(string)
		if !ok {
			return LoginRequest{}, invalidLogin()
		}
		switch name {
		case "email", "password", "protocol_version", "session_transport", "client_id":
		default:
			return LoginRequest{}, invalidLogin()
		}
		if _, exists := fields[name]; exists {
			return LoginRequest{}, invalidLogin()
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return LoginRequest{}, invalidLogin()
		}
		fields[name] = value
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') {
		return LoginRequest{}, invalidLogin()
	}
	if _, err := decoder.Token(); err != io.EOF {
		return LoginRequest{}, invalidLogin()
	}

	// Compare positive JSON integer literals exactly. In particular, a valid
	// positive integer larger than int64 is incompatible, not an invalid type.
	revision := fields["protocol_version"]
	if !positiveInteger(revision) {
		return LoginRequest{}, &HTTPError{
			Status: http.StatusBadRequest,
			Error: HTTPErrorData{Code: "invalid-protocol-version"},
		}
	}
	if string(revision) != strconv.FormatInt(Version, 10) {
		return LoginRequest{}, &HTTPError{
			Status: http.StatusConflict,
			Error: HTTPErrorData{
				Code: "incompatible-protocol",
				Details: struct {
					ClientVersion json.Number `json:"client_version"`
					ServerVersion int64       `json:"server_version"`
				}{ClientVersion: json.Number(revision), ServerVersion: Version},
			},
		}
	}

	request := LoginRequest{ProtocolVersion: Version, SessionTransport: "cookie"}
	var invalid []string
	var ok bool
	request.Email, ok = loginString(fields["email"])
	if !ok || request.Email == "" {
		invalid = append(invalid, "email")
	}
	request.Password, ok = loginString(fields["password"])
	if !ok {
		invalid = append(invalid, "password")
	}
	if value, present := fields["session_transport"]; present {
		request.SessionTransport, ok = loginString(value)
		if !ok || (request.SessionTransport != "cookie" && request.SessionTransport != "bearer") {
			invalid = append(invalid, "session_transport")
		} else if request.SessionTransport == "bearer" && hasOrigin {
			invalid = append(invalid, "session_transport")
		}
	}
	if value, present := fields["client_id"]; present {
		request.ClientID, ok = loginString(value)
		if !ok || !validClientID(request.ClientID) {
			invalid = append(invalid, "client_id")
		}
	}
	if len(invalid) != 0 {
		return LoginRequest{}, invalidLogin(invalid...)
	}
	return request, nil
}

func positiveInteger(value json.RawMessage) bool {
	if len(value) == 0 || value[0] < '1' || value[0] > '9' {
		return false
	}
	for _, b := range value[1:] {
		if b < '0' || b > '9' {
			return false
		}
	}
	return true
}

func loginString(value json.RawMessage) (string, bool) {
	if len(value) == 0 || value[0] != '"' {
		return "", false
	}
	var result string
	if err := json.Unmarshal(value, &result); err != nil {
		return "", false
	}
	return result, true
}

func validClientID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		b := id[i]
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' ||
			b >= '0' && b <= '9' || b == '.' || b == '-' || b == '_') {
			return false
		}
	}
	return true
}
