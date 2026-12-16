package imap

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/kiliant/go-imap/imapclient"
)

func TestAuthenticatePassword(t *testing.T) {
	const password = "test-password"
	for _, tc := range []struct {
		name string
		capabilities string
		mode string
	}{
		{"password SASL excludes OAuth", "AUTH=OAUTHBEARER AUTH=PLAIN SASL-IR", "PLAIN"},
		{"LOGIN fallback", "AUTH=XOAUTH2", "LOGIN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serverTLS, clientTLS := testTLS(t)
			server, done := testIMAPServer(t, "tls", func(conn net.Conn) error {
				secure := tls.Server(conn, serverTLS)
				if _, err := fmt.Fprint(secure, "* OK ready\r\n"); err != nil {
					return err
				}
				reader := bufio.NewReader(secure)
				if err := authTestCapability(secure, reader, "IMAP4rev1 "+tc.capabilities, true); err != nil {
					return err
				}
				line, err := reader.ReadString('\n')
				if err != nil {
					return err
				}
				fields := strings.Fields(line)
				if tc.mode == "PLAIN" {
					expected := base64.StdEncoding.EncodeToString([]byte("\x00user@example.com\x00"+password))
					if len(fields) != 4 || fields[1] != "AUTHENTICATE" || fields[2] != "PLAIN" || fields[3] != expected {
						return fmt.Errorf("unexpected SASL exchange")
					}
				} else if len(fields) != 4 || fields[1] != "LOGIN" ||
					strings.Trim(fields[2], "\"") != "user@example.com" || strings.Trim(fields[3], "\"") != password {
					return fmt.Errorf("unexpected LOGIN exchange")
				}
				if _, err := fmt.Fprintf(secure, "%s OK authenticated\r\n", fields[0]); err != nil {
					return err
				}
				if err := authTestCapability(secure, reader, "IMAP4rev1 CONDSTORE NOTIFY", true); err != nil {
					return err
				}
				if _, err := reader.ReadString('\n'); err == nil {
					return fmt.Errorf("unexpected additional command")
				}
				return nil
			})
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			client, err := authenticate(ctx, server, password, imapclient.Options{TLSConfig: clientTLS})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if client.State() != imapclient.StateAuthenticated || !client.Supports("CONDSTORE") || !client.Supports("NOTIFY") {
				t.Error("authentication or capability refresh failed")
			}
			_ = client.Close()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func authTestCapability(conn net.Conn, reader *bufio.Reader, caps string, success bool) error {
	line, err := reader.ReadString('\n')
	if err != nil {
		return err
	}
	fields := strings.Fields(line)
	if len(fields) != 2 || fields[1] != "CAPABILITY" {
		return fmt.Errorf("expected CAPABILITY")
	}
	if success {
		_, err = fmt.Fprintf(conn, "* CAPABILITY %s\r\n%s OK capability\r\n", caps, fields[0])
	} else {
		_, err = fmt.Fprintf(conn, "%s NO capability unavailable\r\n", fields[0])
	}
	return err
}

func TestAuthenticationFailureClassification(t *testing.T) {
	const password = "sensitive-password"
	for _, tc := range []struct {
		name string
		reply string
		postCapabilityFailure bool
		want error
	}{
		{"explicit rejection", "NO [AUTHENTICATIONFAILED] sensitive-password", false, ErrInvalidCredentials},
		{"legacy rejection", "NO authentication failed", false, ErrInvalidCredentials},
		{"temporary server failure", "NO [UNAVAILABLE] retry later", false, ErrConnectionFailed},
		{"bad command", "BAD invalid command", false, ErrConnectionFailed},
		{"post-auth capability failure", "OK authenticated", true, ErrConnectionFailed},
		{"transport disconnect", "", false, ErrConnectionFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serverTLS, clientTLS := testTLS(t)
			server, done := testIMAPServer(t, "tls", func(conn net.Conn) error {
				secure := tls.Server(conn, serverTLS)
				if _, err := fmt.Fprint(secure, "* OK ready\r\n"); err != nil {
					return err
				}
				reader := bufio.NewReader(secure)
				if err := authTestCapability(secure, reader, "IMAP4rev1 AUTH=PLAIN SASL-IR", true); err != nil {
					return err
				}
				line, err := reader.ReadString('\n')
				if err != nil {
					return err
				}
				fields := strings.Fields(line)
				if len(fields) != 4 || fields[1] != "AUTHENTICATE" || fields[2] != "PLAIN" {
					return fmt.Errorf("expected AUTHENTICATE PLAIN")
				}
				if tc.reply == "" {
					return nil
				}
				if _, err := fmt.Fprintf(secure, "%s %s\r\n", fields[0], tc.reply); err != nil {
					return err
				}
				if tc.postCapabilityFailure {
					if err := authTestCapability(secure, reader, "", false); err != nil {
						return err
					}
				}
				if _, err := reader.ReadString('\n'); err == nil {
					return fmt.Errorf("unexpected authentication retry")
				}
				return nil
			})
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			client, err := authenticate(ctx, server, password, imapclient.Options{TLSConfig: clientTLS})
			if client != nil {
				_ = client.Close()
				t.Fatal("authentication failure returned a connection")
			}
			if !errors.Is(err, tc.want) || strings.Contains(err.Error(), password) {
				t.Fatalf("unexpected authentication classification: %v", err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAuthenticationRejectsDisabledLogin(t *testing.T) {
	serverTLS, clientTLS := testTLS(t)
	server, done := testIMAPServer(t, "tls", func(conn net.Conn) error {
		secure := tls.Server(conn, serverTLS)
		if _, err := fmt.Fprint(secure, "* OK ready\r\n"); err != nil {
			return err
		}
		reader := bufio.NewReader(secure)
		if err := authTestCapability(secure, reader, "IMAP4rev1 LOGINDISABLED AUTH=XOAUTH2", true); err != nil {
			return err
		}
		if _, err := reader.ReadString('\n'); err == nil {
			return fmt.Errorf("unexpected credential transmission")
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := authenticate(ctx, server, "password", imapclient.Options{TLSConfig: clientTLS})
	if client != nil || !errors.Is(err, ErrConnectionFailed) {
		t.Fatalf("disabled LOGIN: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
