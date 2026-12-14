package protocol

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestParseLoginRequest(t *testing.T) {
	request, failure := ParseLoginRequest([]byte(`{"email":"user","password":"  secret  ","protocol_version":1}`), true)
	if failure != nil || request.Email != "user" || request.Password != "  secret  " ||
		request.ProtocolVersion != Version || request.SessionTransport != "cookie" || request.ClientID != "" {
		t.Fatal("default cookie login or exact credential handling failed")
	}
	request, failure = ParseLoginRequest([]byte(`{"email":"user@example.com","password":"secret","protocol_version":1,"session_transport":"bearer","client_id":"Client_1.a-b"}`), false)
	if failure != nil || request.SessionTransport != "bearer" || request.ClientID != "Client_1.a-b" {
		t.Fatal("bearer login or client identifier binding failed")
	}
	// The password is a required string. IMAP, not the JSON decoder, decides
	// whether its supplied value authenticates successfully.
	request, failure = ParseLoginRequest([]byte(`{"email":"user","password":"","protocol_version":1}`), false)
	if failure != nil || request.Password != "" {
		t.Fatal("password value was changed or rejected by the parser")
	}
}

func TestLoginProtocolVersion(t *testing.T) {
	for _, value := range []string{"null", "0", "-1", "1.0", "1e0", `"1"`, "true", "[]", "{}"} {
		body := fmt.Sprintf(`{"email":"user","password":"secret","protocol_version":%s}`, value)
		request, failure := ParseLoginRequest([]byte(body), false)
		if failure == nil || failure.Status != http.StatusBadRequest || failure.Error.Code != "invalid-protocol-version" || request != (LoginRequest{}) {
			t.Fatalf("invalid revision %s accepted or misclassified", value)
		}
	}
	_, failure := ParseLoginRequest([]byte(`{"email":"user","password":"secret"}`), false)
	if failure == nil || failure.Error.Code != "invalid-protocol-version" {
		t.Fatal("missing revision misclassified")
	}
	for _, value := range []string{"2", "999999999999999999999999999999"} {
		body := fmt.Sprintf(`{"email":"user","password":"secret","protocol_version":%s}`, value)
		request, failure := ParseLoginRequest([]byte(body), false)
		if failure == nil || failure.Status != http.StatusConflict || failure.Error.Code != "incompatible-protocol" || request != (LoginRequest{}) {
			t.Fatal("incompatible revision misclassified")
		}
		encoded, err := json.Marshal(failure)
		expected := fmt.Sprintf(`{"error":{"code":"incompatible-protocol","details":{"client_version":%s,"server_version":1}}}`, value)
		if err != nil || string(encoded) != expected {
			t.Fatalf("incompatible revision envelope: %s, %v", encoded, err)
		}
	}
}

func TestLoginRejectsInvalidContract(t *testing.T) {
	for _, tc := range []struct {
		body string
		origin bool
	}{
		{`null`, false},
		{`[]`, false},
		{`{"email":"user","password":"secret","protocol_version":1`, false},
		{`{"email":"user","password":"secret","protocol_version":1} {}`, false},
		{`{"email":"user","password":"secret","protocol_version":1,"email":"other"}`, false},
		{`{"email":"user","password":"secret","protocol_version":1,"protocol_version":2}`, false},
		{`{"email":"user","password":"secret","protocol_version":1,"Email":"other"}`, false},
		{`{"email":"user","password":"secret","protocol_version":1,"client_preferences":{}}`, false},
		{`{"password":"secret","protocol_version":1}`, false},
		{`{"email":null,"password":"secret","protocol_version":1}`, false},
		{`{"email":"","password":"secret","protocol_version":1}`, false},
		{`{"email":"user","protocol_version":1}`, false},
		{`{"email":"user","password":null,"protocol_version":1}`, false},
		{`{"email":"user","password":7,"protocol_version":1}`, false},
		{`{"email":"user","password":"secret","protocol_version":1,"session_transport":null}`, false},
		{`{"email":"user","password":"secret","protocol_version":1,"session_transport":"other"}`, false},
		{`{"email":"user","password":"secret","protocol_version":1,"session_transport":"bearer"}`, true},
		{`{"email":"user","password":"secret","protocol_version":1,"client_id":null}`, false},
		{`{"email":"user","password":"secret","protocol_version":1,"client_id":""}`, false},
		{`{"email":"user","password":"secret","protocol_version":1,"client_id":"bad id"}`, false},
		{`{"email":"user","password":"secret","protocol_version":1,"client_id":"é"}`, false},
	} {
		request, failure := ParseLoginRequest([]byte(tc.body), tc.origin)
		if failure == nil || failure.Status != http.StatusBadRequest || failure.Error.Code != "invalid-login-request" || request != (LoginRequest{}) {
			t.Fatal("invalid contract accepted or misclassified")
		}
		encoded, err := json.Marshal(failure)
		if err != nil || strings.Contains(string(encoded), "secret") {
			t.Fatal("error disclosed credentials")
		}
	}
}

func TestLoginClientIDBoundaries(t *testing.T) {
	for _, size := range []int{128, 129} {
		body := fmt.Sprintf(`{"email":"user","password":"secret","protocol_version":1,"client_id":"%s"}`, strings.Repeat("x", size))
		request, failure := ParseLoginRequest([]byte(body), false)
		if size == 128 {
			if failure != nil || len(request.ClientID) != size {
				t.Fatal("valid client ID rejected")
			}
		} else if failure == nil || failure.Error.Code != "invalid-login-request" {
			t.Fatal("oversized client ID accepted")
		}
	}
	_, failure := ParseLoginRequest([]byte(`{"email":"user","password":"secret","protocol_version":1,"client_id":"invalid!"}`), false)
	encoded, err := json.Marshal(failure)
	if err != nil || string(encoded) != `{"error":{"code":"invalid-login-request","details":{"fields":["client_id"]}}}` {
		t.Fatalf("invalid client ID envelope: %s, %v", encoded, err)
	}
}
