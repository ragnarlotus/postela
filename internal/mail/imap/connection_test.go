package imap

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"math/big"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
)

func testTLS(t *testing.T) (*tls.Config, *tls.Config) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}},
		&tls.Config{RootCAs: roots}
}

// Serve exactly one connection. Bound the server lifetime and expose its
// result so successful tests verify the expected wire-level exchange.
func testIMAPServer(t *testing.T, mode string, serve func(net.Conn) error) (config.ResolvedMailServer, <-chan error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func(){ _ = listener.Close() })
	host, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.ParseInt(portText, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5*time.Second))
		done <- serve(conn)
	}()
	return config.ResolvedMailServer{MailServer: config.MailServer{Host:host, Port:port, Encryption:mode}, Username:"user@example.com"}, done
}

func TestConnectTLS(t *testing.T) {
	serverTLS, clientTLS := testTLS(t)
	server, done := testIMAPServer(t, "tls", func(conn net.Conn) error {
		secure := tls.Server(conn, serverTLS)
		if err := secure.Handshake(); err != nil {
			return err
		}
		if _, err := fmt.Fprint(secure, "* OK [CAPABILITY IMAP4rev1] ready\r\n"); err != nil {
			return err
		}
		_, err := bufio.NewReader(secure).ReadString('\n')
		// The client closes without issuing an authentication command.
		if err == nil {
			return fmt.Errorf("unexpected command")
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := connect(ctx, server, imapclient.Options{TLSConfig: clientTLS})
	if err != nil {
		t.Fatal(err)
	}
	if client.State() != imapclient.StateNotAuthenticated {
		t.Error("connection must not authenticate")
	}
	_ = client.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestConnectStartTLS(t *testing.T) {
	serverTLS, clientTLS := testTLS(t)
	server, done := testIMAPServer(t, "starttls", func(conn net.Conn) error {
		if _, err := fmt.Fprint(conn, "* OK [CAPABILITY IMAP4rev1 STARTTLS] ready\r\n"); err != nil {
			return err
		}
		line, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil {
			return err
		}
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[1] != "STARTTLS" {
			return fmt.Errorf("expected STARTTLS, got %q", line)
		}
		if _, err := fmt.Fprintf(conn, "%s OK begin TLS\r\n", fields[0]); err != nil {
			return err
		}
		secure := tls.Server(conn, serverTLS)
		if err := secure.Handshake(); err != nil {
			return err
		}
		reader := bufio.NewReader(secure)
		line, err = reader.ReadString('\n')
		if err != nil {
			return err
		}
		fields = strings.Fields(line)
		if len(fields) != 2 || fields[1] != "CAPABILITY" {
			return fmt.Errorf("expected post-TLS CAPABILITY, got %q", line)
		}
		if _, err := fmt.Fprintf(secure, "* CAPABILITY IMAP4rev1 AUTH=PLAIN\r\n%s OK capability\r\n", fields[0]); err != nil {
			return err
		}
		_, err = reader.ReadString('\n')
		if err == nil {
			return fmt.Errorf("unexpected command")
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := connect(ctx, server, imapclient.Options{TLSConfig: clientTLS})
	if err != nil {
		t.Fatal(err)
	}
	if !client.Supports("AUTH=PLAIN") || client.Supports("STARTTLS") {
		t.Error("expected refreshed secure capabilities")
	}
	_ = client.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestConnectRejectsUntrustedTLS(t *testing.T) {
	serverTLS, _ := testTLS(t)
	server, done := testIMAPServer(t, "tls", func(conn net.Conn) error {
		return tls.Server(conn, serverTLS).Handshake()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := Connect(ctx, server, nil)
	if client != nil || !errors.Is(err, ErrConnectionFailed) {
		t.Fatalf("untrusted certificate accepted: %v", err)
	}
	<-done
}

func TestConnectRejectsPreauthenticatedGreeting(t *testing.T) {
	serverTLS, clientTLS := testTLS(t)
	server, done := testIMAPServer(t, "tls", func(conn net.Conn) error {
		secure := tls.Server(conn, serverTLS)
		_, err := fmt.Fprint(secure, "* PREAUTH ready\r\n")
		if err != nil {
			return err
		}
		_, _ = bufio.NewReader(secure).ReadString('\n')
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := connect(ctx, server, imapclient.Options{TLSConfig: clientTLS})
	if client != nil || !errors.Is(err, ErrConnectionFailed) {
		t.Fatalf("PREAUTH accepted: %v", err)
	}
	<-done
}

func TestConnectRejectsFailedStartTLS(t *testing.T) {
	server, done := testIMAPServer(t, "starttls", func(conn net.Conn) error {
		if _, err := fmt.Fprint(conn, "* OK [CAPABILITY IMAP4rev1 STARTTLS] ready\r\n"); err != nil {
			return err
		}
		reader := bufio.NewReader(conn)
		line, err := reader.ReadString('\n')
		if err != nil {
			return err
		}
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[1] != "STARTTLS" {
			return fmt.Errorf("unexpected command %q", line)
		}
		if _, err := fmt.Fprintf(conn, "%s NO TLS unavailable\r\n", fields[0]); err != nil {
			return err
		}
		if line, err = reader.ReadString('\n'); err == nil {
			return fmt.Errorf("unexpected cleartext fallback %q", line)
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := Connect(ctx, server, nil)
	if client != nil || !errors.Is(err, ErrConnectionFailed) {
		t.Fatalf("failed STARTTLS accepted: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestConnectDeadline(t *testing.T) {
	server, done := testIMAPServer(t, "tls", func(conn net.Conn) error {
		// Consume but never answer the TLS handshake.
		buf := make([]byte, 4096)
		for {
			if _, err := conn.Read(buf); err != nil {
				return nil
			}
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	client, err := Connect(ctx, server, nil)
	if client != nil || !errors.Is(err, ErrConnectionFailed) {
		t.Fatalf("expected timeout: %v", err)
	}
	<-done
}
