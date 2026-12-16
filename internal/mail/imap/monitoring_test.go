package imap

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/kiliant/go-imap/imapclient"
)

func TestPrepareMonitoring(t *testing.T) {
	for _, tc := range []struct {
		name         string
		capabilities string
		enableReply  string
		notifyReply  string
		want         error
	}{
		{"required capabilities", "NOTIFY CONDSTORE ENABLE", "* ENABLED CONDSTORE\r\n%s OK enabled\r\n", "OK subscribed", nil},
		{"missing NOTIFY", "CONDSTORE ENABLE", "", "", ErrUnsupportedCapabilities},
		{"missing CONDSTORE", "NOTIFY ENABLE", "", "", ErrUnsupportedCapabilities},
		{"missing ENABLE", "NOTIFY CONDSTORE", "", "", ErrUnsupportedCapabilities},
		{"ENABLE refused", "NOTIFY CONDSTORE ENABLE", "%s NO unavailable\r\n", "", ErrMonitoringFailed},
		{"ENABLE omits CONDSTORE", "NOTIFY CONDSTORE ENABLE", "* ENABLED\r\n%s OK enabled\r\n", "", ErrMonitoringFailed},
		{"NOTIFY refused", "NOTIFY CONDSTORE ENABLE", "* ENABLED CONDSTORE\r\n%s OK enabled\r\n", "NO unavailable", ErrMonitoringFailed},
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
					return fmt.Errorf("expected password authentication")
				}
				if _, err := fmt.Fprintf(secure, "%s OK authenticated\r\n", fields[0]); err != nil {
					return err
				}
				if err := authTestCapability(secure, reader, "IMAP4rev1 "+tc.capabilities, true); err != nil {
					return err
				}
				if tc.enableReply != "" {
					line, err := reader.ReadString('\n')
					if err != nil {
						return err
					}
					fields := strings.Fields(line)
					if len(fields) != 3 || fields[1] != "ENABLE" || fields[2] != "CONDSTORE" {
						return fmt.Errorf("unexpected ENABLE command: %q", line)
					}
					if _, err := fmt.Fprintf(secure, tc.enableReply, fields[0]); err != nil {
						return err
					}
				}
				if tc.notifyReply != "" {
					line, err := reader.ReadString('\n')
					if err != nil {
						return err
					}
					tag, command, _ := strings.Cut(strings.TrimSpace(line), " ")
					expected := "NOTIFY SET (PERSONAL (MESSAGENEW MESSAGEEXPUNGE FLAGCHANGE MAILBOXNAME SUBSCRIPTIONCHANGE))"
					if strings.ToUpper(command) != expected {
						return fmt.Errorf("unexpected NOTIFY command: %q", command)
					}
					if _, err := fmt.Fprintf(secure, "%s %s\r\n", tag, tc.notifyReply); err != nil {
						return err
					}
					if tc.want == nil {
						if _, err := fmt.Fprint(secure, "* STATUS INBOX (MESSAGES 7)\r\n"); err != nil {
							return err
						}
					}
				}
				if line, err = reader.ReadString('\n'); err == nil {
					return fmt.Errorf("unexpected command after monitoring setup: %q", line)
				}
				return nil
			})
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			events := make(chan *imapclient.StatusData, 1)
			client, err := authenticate(ctx, server, "test-password", imapclient.Options{TLSConfig: clientTLS, UnilateralData: &imapclient.UnilateralDataHandler{
				Status: func(data *imapclient.StatusData) {
					select {
					case events <- data:
					default:
					}
				},
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			// Check mandatory capabilities without issuing a command or closing
			// the independently authenticated connection before monitoring setup.
			requiredErr := ValidateRequiredCapabilities(client)
			if errors.Is(tc.want, ErrUnsupportedCapabilities) {
				if !errors.Is(requiredErr, ErrUnsupportedCapabilities) {
					t.Fatalf("required capabilities error = %v", requiredErr)
				}
			} else if requiredErr != nil {
				t.Fatal(requiredErr)
			}
			if client.State() != imapclient.StateAuthenticated {
				t.Fatal("capability validation closed the authenticated connection")
			}
			err = PrepareMonitoring(ctx, client)
			if !errors.Is(err, tc.want) {
				t.Fatalf("setup error = %v; want %v", err, tc.want)
			}
			if tc.want == nil {
				if !client.EnabledCapabilities()["CONDSTORE"] || client.State() != imapclient.StateAuthenticated {
					t.Fatal("monitoring connection not ready")
				}
				select {
				case event := <-events:
					if event == nil {
						t.Fatal("missing STATUS data")
					}
				case <-ctx.Done():
					t.Fatal("unsolicited STATUS not delivered")
				}
			} else if client.State() != imapclient.StateLogout {
				t.Fatal("failed setup must close the connection")
			}
			_ = client.Close()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOpenMonitoring(t *testing.T) {
	serverTLS, clientTLS := testTLS(t)
	sendEvent := make(chan struct{})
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
			return fmt.Errorf("expected password authentication")
		}
		if _, err := fmt.Fprintf(secure, "%s OK authenticated\r\n", fields[0]); err != nil {
			return err
		}
		if err := authTestCapability(secure, reader, "IMAP4rev1 NOTIFY CONDSTORE ENABLE", true); err != nil {
			return err
		}
		line, err = reader.ReadString('\n')
		if err != nil {
			return err
		}
		tag, command, _ := strings.Cut(strings.TrimSpace(line), " ")
		if command != "ENABLE CONDSTORE" {
			return fmt.Errorf("unexpected ENABLE command: %q", command)
		}
		if _, err := fmt.Fprintf(secure, "* ENABLED CONDSTORE\r\n%s OK enabled\r\n", tag); err != nil {
			return err
		}
		line, err = reader.ReadString('\n')
		if err != nil {
			return err
		}
		tag, command, _ = strings.Cut(strings.TrimSpace(line), " ")
		if strings.ToUpper(command) != "NOTIFY SET (PERSONAL (MESSAGENEW MESSAGEEXPUNGE FLAGCHANGE MAILBOXNAME SUBSCRIPTIONCHANGE))" {
			return fmt.Errorf("unexpected NOTIFY command: %q", command)
		}
		if _, err := fmt.Fprintf(secure, "%s OK subscribed\r\n", tag); err != nil {
			return err
		}
		select {
		case <-sendEvent:
		case <-time.After(4 * time.Second):
			return fmt.Errorf("test did not release notification")
		}
		_, err = fmt.Fprint(secure, "* STATUS INBOX (MESSAGES 7)\r\n* BYE server shutdown\r\n")
		return err
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	events := make(chan *imapclient.StatusData, 1)
	handler := &imapclient.UnilateralDataHandler{
		Status: func(data *imapclient.StatusData) {
			select {
			case events <- data:
			default:
			}
		},
	}
	// These are test settings, not deployment defaults.
	keepAlive := net.KeepAliveConfig{Enable: true, Idle: time.Second, Interval: time.Second, Count: 3}
	client, err := openMonitoring(ctx, server, "test-password", handler, keepAlive, clientTLS)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if client.State() != imapclient.StateAuthenticated || !client.EnabledCapabilities()["CONDSTORE"] {
		t.Fatal("monitor is not operational")
	}
	cancel()
	select {
	case <-client.Done():
		t.Fatal("monitor closed with the completed setup context")
	default:
	}
	close(sendEvent)
	wait, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	select {
	case event := <-events:
		if event == nil {
			t.Fatal("missing STATUS data")
		}
	case <-wait.Done():
		t.Fatal("monitor did not deliver the event after setup cancellation")
	}
	select {
	case <-client.Done():
	case <-wait.Done():
		t.Fatal("monitor did not report remote termination")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestOpenMonitoringCredentialRejection(t *testing.T) {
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
			return fmt.Errorf("expected password authentication")
		}
		if _, err := fmt.Fprintf(secure, "%s NO [AUTHENTICATIONFAILED] sensitive-password\r\n", fields[0]); err != nil {
			return err
		}
		if _, err := reader.ReadString('\n'); err == nil {
			return fmt.Errorf("connection remained operational after rejection")
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := openMonitoring(ctx, server, "sensitive-password", nil, net.KeepAliveConfig{Enable: true}, clientTLS)
	if client != nil || !errors.Is(err, ErrMonitoringFailed) || errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unexpected monitoring authentication result: %v", err)
	}
	if strings.Contains(err.Error(), "sensitive-password") {
		t.Fatal("monitoring error leaked credentials")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
