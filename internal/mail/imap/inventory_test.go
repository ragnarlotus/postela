package imap

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/kiliant/go-imap/imapclient"
)

func TestListInventory(t *testing.T) {
	for _, tc := range []struct {
		name       string
		capability string
		reply      string
		fail       bool
	}{
		{"extended inventory", "SPECIAL-USE", "OK listed", false},
		{"basic inventory", "", "OK listed", false},
		{"definitive failure with partial results", "SPECIAL-USE", "NO unavailable", true},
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
				caps := strings.TrimSpace("IMAP4rev1 " + tc.capability)
				if err := authTestCapability(secure, reader, caps, true); err != nil {
					return err
				}
				line, err = reader.ReadString('\n')
				if err != nil {
					return err
				}
				tag, command, _ := strings.Cut(strings.TrimSpace(line), " ")
				expected := "LIST \"\" \"*\""
				// The wildcard is also legal as an unquoted list-mailbox.
				command = strings.Replace(command, " \"\" *", " \"\" \"*\"", 1)
				if tc.capability != "" {
					expected += " RETURN (SPECIAL-USE)"
				}
				if command != expected {
					return fmt.Errorf("unexpected LIST command: %q", command)
				}
				if _, err := fmt.Fprint(secure, "* LIST () \".\" INBOX\r\n"+
					"* LIST (\\Noselect) \".\" \"Parent\"\r\n"+
					"* LIST (\\Sent) \".\" \"Parent.Sent Mail\"\r\n"+
					"* LIST () \".\" \"Unsubscribed\"\r\n"); err != nil {
					return err
				}
				if _, err := fmt.Fprintf(secure, "%s %s\r\n", tag, tc.reply); err != nil {
					return err
				}
				if _, err := reader.ReadString('\n'); err == nil {
					return fmt.Errorf("unexpected additional command")
				}
				return nil
			})
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			client, err := authenticate(ctx, server, "test-password", imapclient.Options{TLSConfig: clientTLS})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			inventory, err := ListInventory(ctx, client)
			if tc.fail {
				if err == nil || inventory != nil {
					t.Fatal("partial failed inventory accepted")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if len(inventory) != 4 || inventory[0].Mailbox != "INBOX" ||
					inventory[1].Mailbox != "Parent" || inventory[1].Delimiter != '.' ||
					len(inventory[1].Attrs) != 1 || string(inventory[1].Attrs[0]) != `\Noselect` ||
					inventory[2].Mailbox != "Parent.Sent Mail" ||
					len(inventory[2].Attrs) != 1 || string(inventory[2].Attrs[0]) != `\Sent` ||
					inventory[3].Mailbox != "Unsubscribed" {
					t.Fatal("LIST inventory lost names, hierarchy, attributes or unsubscribed mailboxes")
				}
			}
			_ = client.Close()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestListInventoryRequiresAuthenticatedConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if inventory, err := ListInventory(ctx, nil); err == nil || inventory != nil {
		t.Fatal("missing connection accepted")
	}
}
