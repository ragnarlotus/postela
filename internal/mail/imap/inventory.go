package imap

import (
	"context"
	"fmt"

	"github.com/kiliant/go-imap/imapclient"
)

// ListInventory obtains the full mailbox inventory on an authenticated
// operation connection. Do not use the dedicated NOTIFY connection: its
// unsolicited LIST events could be collected as command results.
// The caller owns the connection, retry policy and overall deadline.
func ListInventory(ctx context.Context, client *imapclient.Client) ([]*imapclient.ListData, error) {
	if client == nil || client.State() != imapclient.StateAuthenticated {
		return nil, fmt.Errorf("mailbox inventory requires an authenticated unselected connection")
	}
	if _, ok := ctx.Deadline(); !ok {
		return nil, fmt.Errorf("mailbox inventory requires a deadline")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var options *imapclient.ListOptions
	if client.Supports("SPECIAL-USE") {
		// RFC 6154: request attributes without filtering the inventory.
		options = &imapclient.ListOptions{
			ReturnOptions: []imapclient.ListReturnOption{
				imapclient.ListReturnOptionKeyword("SPECIAL-USE"),
			},
		}
	}
	inventory, err := client.List("", "*", options).Wait(ctx)
	if err != nil {
		// Preserve the protocol error for the caller's retry classification.
		// Never return a partial inventory as a successful result.
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if inventory == nil {
		inventory = make([]*imapclient.ListData, 0)
	}
	return inventory, nil
}
