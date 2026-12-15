package server

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/session"
)

func testLoginProtection(t *testing.T, expose bool, output io.Writer) *loginProtection {
	t.Helper()
	var cfg config.Config
	cfg.Authentication.MaxFailedAttemptsPerIP = 3
	cfg.Authentication.AttemptWindowSeconds = 600
	cfg.Authentication.BlockDurationSeconds = 2592000
	cfg.Authentication.ExposeBlockExpiration = expose
	proxies, err := NewTrustedProxies([]string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	protection, err := newLoginProtection(cfg, proxies, slog.New(slog.NewJSONHandler(output,nil)))
	if err != nil {
		t.Fatal(err)
	}
	return protection
}

type forbiddenLoginBody struct {
	t *testing.T
}

func (b forbiddenLoginBody) Read([]byte) (int,error) {
	b.t.Fatal("blocked request body was read")
	return 0, io.EOF
}
func (b forbiddenLoginBody) Close() error { return nil }

const validLoginJSON = `{"email":"user@example.com","password":"sensitive-password","protocol_version":1}`

func TestLoginProtectionRejectsBlockedIPBeforeBody(t *testing.T) {
	for _, expose := range []bool{false,true} {
		t.Run(strconv.FormatBool(expose),func(t *testing.T){
			var logs bytes.Buffer
			p := testLoginProtection(t,expose,&logs)
			ip := netip.MustParseAddr("198.51.100.10")
			for i:=0;i<3;i++ {
				if err:=p.recordFailure(ip,fmt.Errorf("sensitive-password: %w",imap.ErrInvalidCredentials));err!=nil{
					t.Fatal(err)
				}
			}
			req:=httptest.NewRequest("POST","https://mail.example.test:8443/login",nil)
			req.RemoteAddr="127.0.0.1:12345"
			req.Header.Set("X-Forwarded-For",ip.String())
			req.Body=forbiddenLoginBody{t:t}
			rec:=httptest.NewRecorder()
			_, gotIP, failure:=p.readRequest(rec,req)
			if failure==nil||failure.Status!=http.StatusTooManyRequests||failure.Error.Code!="authentication-blocked"||gotIP!=ip{
				t.Fatal("blocked IP was not rejected before inspecting input")
			}
			header:=rec.Header().Get("Retry-After")
			if expose {
				n,err:=strconv.ParseInt(header,10,64)
				if err!=nil||n<=0||n>2592000{
					t.Fatal("invalid Retry-After header")
				}
			} else if header!=""{
				t.Fatal("block expiration disclosed without permission")
			}
			if strings.Contains(logs.String(),"sensitive-password")||!strings.Contains(logs.String(),ip.String())||
				!strings.Contains(logs.String(),`"level":"WARN"`)||!strings.Contains(logs.String(),"authentication-blocked"){
				t.Fatal("authentication logs lack safe context or expose a secret")
			}
			// A different client behind the same proxy is not blocked.
			req=httptest.NewRequest("POST","https://mail.example.test:8443/login",strings.NewReader(validLoginJSON))
			req.RemoteAddr="127.0.0.1:12345"
			req.Header.Set("X-Forwarded-For","198.51.100.11")
			req.Header.Set("Content-Type","application/json")
			request,_,failure:=p.readRequest(httptest.NewRecorder(),req)
			if failure!=nil||request.Email!="user@example.com"{
				t.Fatal("unrelated client was blocked")
			}
		})
	}
}

func TestLoginProtectionCountsOnlyCredentialRejections(t *testing.T) {
	p:=testLoginProtection(t,false,io.Discard)
	ip:=netip.MustParseAddr("198.51.100.10")
	for _,failure:=range []error{
		nil, imap.ErrConnectionFailed,imap.ErrMonitoringFailed,imap.ErrUnsupportedCapabilities,
		config.ErrLoginDomainNotConfigured,session.ErrAccountSessionLimit,session.ErrGlobalSessionLimit,
		errors.New("other error"),
	}{
		if err:=p.recordFailure(ip,failure);err!=nil{t.Fatal(err)}
	}
	for i:=0;i<2;i++{
		if err:=p.recordFailure(ip,imap.ErrInvalidCredentials);err!=nil{t.Fatal(err)}
	}
	if until,err:=p.limiter.BlockedUntil(ip);err!=nil||!until.IsZero(){
		t.Fatal("noncredential failures counted")
	}
	if err:=p.recordFailure(ip,imap.ErrInvalidCredentials);err!=nil{t.Fatal(err)}
	until,err:=p.limiter.BlockedUntil(ip)
	if err!=nil||until.IsZero(){t.Fatal("third rejection did not block")}
	if err:=p.recordFailure(ip,imap.ErrInvalidCredentials);err!=nil{t.Fatal(err)}
	if after,err:=p.limiter.BlockedUntil(ip);err!=nil||!after.Equal(until){
		t.Fatal("in-flight rejection extended active block")
	}
}

func TestLoginProtectionValidatesJSONWithoutCountingInputFailures(t *testing.T) {
	p:=testLoginProtection(t,false,io.Discard)
	for _,tc:=range []struct{
		name,contentType,body,origin,wantCode string
	}{
		{"valid","application/json; charset=utf-8",validLoginJSON,"",""},
		{"missing content type","",validLoginJSON,"","invalid-login-request"},
		{"form","application/x-www-form-urlencoded",validLoginJSON,"","invalid-login-request"},
		{"text","text/plain",validLoginJSON,"","invalid-login-request"},
		{"incompatible","application/json",`{"email":"user@example.com","password":"password","protocol_version":2}`,"","incompatible-protocol"},
		{"missing revision","application/json",`{"email":"user@example.com","password":"password"}`,"","invalid-protocol-version"},
		{"browser bearer","application/json",`{"email":"user@example.com","password":"password","protocol_version":1,"session_transport":"bearer"}`,"https://client.example.test:9443","invalid-login-request"},
	}{
		t.Run(tc.name,func(t *testing.T){
			req:=httptest.NewRequest("POST","https://mail.example.test:8443/login",strings.NewReader(tc.body))
			req.RemoteAddr="198.51.100.10:12345"
			if tc.contentType!=""{req.Header.Set("Content-Type",tc.contentType)}
			if tc.origin!=""{req.Header.Set("Origin",tc.origin)}
			request,ip,failure:=p.readRequest(httptest.NewRecorder(),req)
			if tc.wantCode==""{
				if failure!=nil||request.Password!="sensitive-password"{t.Fatal("valid request rejected")}
			}else if failure==nil||failure.Error.Code!=tc.wantCode{
				t.Fatalf("unexpected request failure: %v",failure)
			}
			if err:=p.recordFailure(ip,nil);err!=nil{t.Fatal(err)}
			if until,err:=p.limiter.BlockedUntil(ip);err!=nil||!until.IsZero(){t.Fatal("invalid request counted")}
		})
	}
}

func TestRetryAfterSeconds(t *testing.T) {
	now:=time.Now()
	for _,tc:=range []struct{remaining time.Duration;want int64}{
		{0,1},{-time.Second,1},{time.Millisecond,1},{time.Second,1},{time.Second+time.Millisecond,2},{30*time.Second,30},
	}{
		if got:=retryAfterSeconds(now.Add(tc.remaining),now);got!=tc.want{t.Fatalf("Retry-After = %d; want %d",got,tc.want)}
	}
}

func TestLoginProtectionBodySizeBoundary(t *testing.T) {
	p := testLoginProtection(t, false, io.Discard)
	// Use a valid JSON object with trailing whitespace to isolate the
	// total body-size policy from field validation.
	for _, size := range []int{16383, 16384, 16385} {
		for _, unknownLength := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/unknown-length=%t", size, unknownLength), func(t *testing.T) {
				raw := validLoginJSON + strings.Repeat(" ", size-len(validLoginJSON))
				req := httptest.NewRequest("POST", "https://mail.example.test:8443/login", strings.NewReader(raw))
				req.RemoteAddr = "198.51.100.10:12345"
				req.Header.Set("Content-Type", "application/json")
				if unknownLength {
					req.ContentLength = -1
				}
				request, ip, failure := p.readRequest(httptest.NewRecorder(), req)
				if size <= 16384 {
					if failure != nil || request.Email != "user@example.com" {
						t.Fatal("valid body within limit rejected")
					}
				} else if failure == nil || failure.Status != http.StatusBadRequest || failure.Error.Code != "invalid-login-request" {
					t.Fatal("oversized body not rejected with the approved error")
				}
				if until, err := p.limiter.BlockedUntil(ip); err != nil || !until.IsZero() {
					t.Fatal("body size validation changed the authentication block")
				}
			})
		}
	}
	// The rejected oversized requests must not contribute even one failure.
	ip := netip.MustParseAddr("198.51.100.10")
	for i := 0; i < 2; i++ {
		if err := p.recordFailure(ip, imap.ErrInvalidCredentials); err != nil {
			t.Fatal(err)
		}
	}
	if until, err := p.limiter.BlockedUntil(ip); err != nil || !until.IsZero() {
		t.Fatal("body size rejection contributed to the authentication failure count")
	}
}
