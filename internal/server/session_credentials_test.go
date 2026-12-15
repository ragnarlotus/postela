package server

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestWriteLoginSuccess(t *testing.T) {
	cfg, err := loginServerConfig(testLoginConfig())
	if err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for _, transport := range []session.Transport{session.TransportCookie, session.TransportBearer} {
		rec := httptest.NewRecorder()
		identity := session.Identity{Email:"user@example.com", Transport:transport}
		if err := writeLoginSuccess(rec, identity, token, cfg, map[string]json.RawMessage{}, nil); err != nil {
			t.Fatal(err)
		}
		result := rec.Result()
		defer result.Body.Close()
		if result.StatusCode != http.StatusOK || result.Header.Get("Cache-Control") != "no-store" ||
			result.Header.Get("Content-Type") != "application/json" {
			t.Fatal("incorrect login response metadata")
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
			t.Fatal(err)
		}
		cookies := result.Cookies()
		if transport == session.TransportCookie {
			if len(cookies) != 1 || fields["token"] != nil || strings.Contains(rec.Body.String(), token) {
				t.Fatal("cookie credential not delivered exclusively through Set-Cookie")
			}
			c := cookies[0]
			if c.Name != "__Host-postela_session" || c.Value != token || !c.HttpOnly || !c.Secure ||
				c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" ||
				!c.Expires.IsZero() || c.MaxAge != 0 {
				t.Fatal("session cookie attributes violate the approved policy")
			}
			header := result.Header.Get("Set-Cookie")
			for _, attribute := range []string{"Domain=", "Expires=", "Max-Age="} {
				if strings.Contains(header, attribute) {
					t.Fatal("unexpected session cookie attribute")
				}
			}
		} else if len(result.Header.Values("Set-Cookie")) != 0 || string(fields["token"]) != `"`+token+`"` {
			t.Fatal("bearer credential not delivered exclusively through JSON")
		}
	}
}

func TestWriteLoginSuccessRejectsInvalidResponseBeforeDelivery(t *testing.T) {
	cfg, err := loginServerConfig(testLoginConfig())
	if err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	identity := session.Identity{Email:"user@example.com", Transport:session.TransportCookie}
	for _, tc := range []struct {
		token string
		prefs map[string]json.RawMessage
	}{
		{"invalid", map[string]json.RawMessage{}},
		{token, map[string]json.RawMessage{"page_size":json.RawMessage("invalid")}},
		{token, nil},
	} {
		rec := httptest.NewRecorder()
		if err := writeLoginSuccess(rec, identity, tc.token, cfg, tc.prefs, nil); err == nil {
			t.Fatal("invalid response accepted")
		}
		if rec.Body.Len() != 0 || len(rec.Header()) != 0 {
			t.Fatal("invalid response delivered headers or credentials")
		}
	}
}

func TestRequestSessionCredentials(t *testing.T) {
	proxies, err := NewTrustedProxies([]string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	origins, err := NewAllowedOrigins("https://mail.example.test:8443", []string{"https://client.example.test:9443"})
	if err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	cookie := sessionCookieName+"="+token
	for _, tc := range []struct{
		name string
		cookies, auth []string
		origin string
		plaintext, trusted bool
		want session.Transport
	}{
		{name:"cookie", cookies:[]string{"other=x; "+cookie}, origin:"https://client.example.test:9443", want:session.TransportCookie},
		{name:"bearer", auth:[]string{"bEaReR  "+token}, want:session.TransportBearer},
		{name:"trusted termination", cookies:[]string{cookie}, plaintext:true, trusted:true, want:session.TransportCookie},
		{name:"missing"},
		{name:"conflict", cookies:[]string{cookie}, auth:[]string{"Bearer "+token}},
		{name:"duplicate cookie", cookies:[]string{cookie+"; "+cookie}},
		{name:"duplicate cookie header", cookies:[]string{cookie,cookie}},
		{name:"malformed cookie conflict", cookies:[]string{sessionCookieName+"=bad"}, auth:[]string{"Bearer "+token}},
		{name:"missing cookie equals", cookies:[]string{sessionCookieName}, auth:[]string{"Bearer "+token}},
		{name:"duplicate authorization", auth:[]string{"Bearer "+token,"Bearer "+token}},
		{name:"wrong scheme", auth:[]string{"Basic "+token}},
		{name:"empty authorization", auth:[]string{""}},
		{name:"invalid format", auth:[]string{"Bearer "+strings.Repeat("!",43)}},
		{name:"noncanonical token", auth:[]string{"Bearer "+strings.Repeat("A",42)+"B"}},
		{name:"unauthorized origin", cookies:[]string{cookie}, origin:"https://other.example.test:9443"},
		{name:"untrusted forwarded HTTPS", cookies:[]string{cookie}, plaintext:true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url := "https://mail.example.test:8443/ws?token="+token
			if tc.plaintext {
				url = "http://mail.example.test:8443/ws?token="+token
			}
			req := httptest.NewRequest("GET", url, nil)
			req.RemoteAddr = "198.51.100.10:12345"
			if tc.trusted {
				req.RemoteAddr = "127.0.0.1:12345"
			}
			req.Header.Set("X-Forwarded-Proto", "https")
			req.Header.Set("Sec-WebSocket-Protocol", token)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			for _, value := range tc.cookies {
				req.Header.Add("Cookie", value)
			}
			for _, value := range tc.auth {
				req.Header.Add("Authorization", value)
			}
			gotToken, transport, err := requestSessionCredentials(req, proxies, origins)
			if tc.want == "" {
				if !errors.Is(err, session.ErrInvalidSession) || gotToken != "" || transport != "" {
					t.Fatal("invalid or ambiguous credential accepted")
				}
			} else if err != nil || gotToken != token || transport != tc.want {
				t.Fatal("approved credential not extracted")
			}
		})
	}
}

func TestRequestSessionCredentialsRegistryBinding(t *testing.T) {
	registry, err := session.NewRegistry(10)
	if err != nil {
		t.Fatal(err)
	}
	proxies, err := NewTrustedProxies(nil)
	if err != nil {
		t.Fatal(err)
	}
	origins, err := NewAllowedOrigins("https://mail.example.test:8443", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, bound := range []session.Transport{session.TransportCookie, session.TransportBearer} {
		identity := session.Identity{Email:"user@example.com",Transport:bound,ProtocolVersion:protocol.Version}
		registered, token, err := registry.Register(identity,"password",3,time.Minute,func() (int64,error) { return 1,nil })
		if err != nil {
			t.Fatal(err)
		}
		for _, presented := range []session.Transport{session.TransportCookie,session.TransportBearer} {
			req := httptest.NewRequest("GET","https://mail.example.test:8443/ws",nil)
			if presented == session.TransportCookie {
				req.AddCookie(sessionCookie(token))
			} else {
				req.Header.Set("Authorization","Bearer "+token)
			}
			value, transport, err := requestSessionCredentials(req,proxies,origins)
			if err != nil {
				t.Fatal(err)
			}
			got, err := registry.Lookup(value,transport,protocol.Version)
			if presented == bound {
				if err != nil || got != registered {
					t.Fatal("correct transport binding rejected")
				}
			} else if !errors.Is(err,session.ErrInvalidSession) {
				t.Fatal("session accepted via different transport")
			}
		}
	}
}
