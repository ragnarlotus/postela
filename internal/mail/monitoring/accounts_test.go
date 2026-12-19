package monitoring

import (
	"context"
	"fmt"
	"maps"
	"net"
	"testing"
	"time"

	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/session"
)

// The opener contract is a successfully authenticated and subscribed
// connection. PREAUTH models its authenticated capability advertisement;
// the IMAP package independently tests the subscription commands.
func capabilityTestClient(t *testing.T, ctx context.Context, advertised string) *imapclient.Client {
	t.Helper()
	local, remote := net.Pipe()
	t.Cleanup(func() { _ = remote.Close() })
	client := imapclient.NewClient(local, nil)
	t.Cleanup(func() { _ = client.Close() })
	if err := remote.SetWriteDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(remote, "* PREAUTH [CAPABILITY IMAP4rev1 NOTIFY CONDSTORE ENABLE %s] ready\r\n", advertised); err != nil {
		t.Fatal(err)
	}
	if err := client.WaitGreeting(ctx, nil); err != nil {
		t.Fatal(err)
	}
	return client
}

func TestAccountCapabilityLifetime(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var accounts Accounts
	const email = "user@example.com"
	const other = "other@example.com"
	ensure := func(email, advertised string) *imapclient.Client {
		t.Helper()
		client := capabilityTestClient(t, ctx, advertised)
		created, err := accounts.Ensure(ctx, email, func(context.Context) (*imapclient.Client, error) {
			return client, nil
		})
		if err != nil || !created {
			t.Fatalf("monitor admission: created=%v err=%v", created, err)
		}
		return client
	}
	check := func(email string, want map[string]bool) {
		t.Helper()
		got, ok := accounts.Capabilities(email)
		if !ok || !maps.Equal(got, want) {
			t.Fatalf("capabilities for %s = %v, present=%v; want %v", email, got, ok, want)
		}
	}
	initial := map[string]bool{"IMAP4REV1": true, "NOTIFY": true, "CONDSTORE": true, "ENABLE": true, "MOVE": true}
	next := map[string]bool{"IMAP4REV1": true, "NOTIFY": true, "CONDSTORE": true, "ENABLE": true, "UIDPLUS": true}
	otherCaps := map[string]bool{"IMAP4REV1": true, "NOTIFY": true, "CONDSTORE": true, "ENABLE": true, "SORT": true}

	failed := ensure(email, "MOVE")
	ensure(other, "SORT")
	first := session.Session{ID: session.ID{1}, Identity: session.Identity{Email: email}}
	second := session.Session{ID: session.ID{2}, Identity: session.Identity{Email: email}}
	accounts.Reconcile(email, []session.Session{first, second})
	before, _ := accounts.Snapshot(email)
	created, err := accounts.Ensure(ctx, email, func(context.Context) (*imapclient.Client, error) {
		t.Fatal("an existing monitor was reopened")
		return nil, nil
	})
	if err != nil || created {
		t.Fatalf("reuse: created=%v err=%v", created, err)
	}
	check(email, initial)
	check(other, otherCaps)
	// A later unchanged observation must also supersede older observations.
	observation := before.capabilitiesObservedAt.Add(time.Nanosecond)
	if !accounts.ObserveCapabilities(email, observation, next) {
		t.Fatal("fresh independent authentication did not update the cache")
	}
	if accounts.ObserveCapabilities(email, observation.Add(time.Nanosecond), next) {
		t.Fatal("unchanged advertisement reported as changed")
	}
	if accounts.ObserveCapabilities(email, observation, initial) {
		t.Fatal("older observation replaced newer unchanged advertisement")
	}
	check(email, next)
	check(other, otherCaps)
	if !accounts.ObserveCapabilities(email, observation.Add(2*time.Nanosecond), initial) {
		t.Fatal("subsequent independent authentication did not restore capabilities")
	}
	snapshot, _ := accounts.Capabilities(email)
	delete(snapshot, "MOVE")
	check(email, initial)

	accounts.Reconcile(email, []session.Session{second})
	after, _ := accounts.Snapshot(email)
	if after.Owner != second.ID || after.capabilities != before.capabilities {
		t.Fatal("ownership transfer replaced the account capability cache")
	}
	if err := failed.Close(); err != nil {
		t.Fatal(err)
	}
	if !accounts.BeginRecovery(email, failed) {
		t.Fatal("monitor recovery was not claimed")
	}
	check(email, initial)
	replacement := capabilityTestClient(t, ctx, "UIDPLUS")
	unrelated, _ := accounts.Snapshot(other)
	if accounts.Restore(email, unrelated.Client, replacement) {
		t.Fatal("stale recovery replaced the monitor")
	}
	check(email, initial)
	if !accounts.Restore(email, failed, replacement) {
		t.Fatal("monitor recovery failed")
	}
	restored, _ := accounts.Snapshot(email)
	if restored.capabilities != before.capabilities {
		t.Fatal("recovery replaced the account cache instance")
	}
	check(email, next)
	check(other, otherCaps)
	if accounts.ObserveCapabilities(email, observation, initial) {
		t.Fatal("pre-recovery authentication overwrote the restored cache")
	}
	check(email, next)

	accounts.Reconcile(email, nil)
	if accounts.ObserveCapabilities(email, time.Now(), initial) {
		t.Fatal("independent authentication recreated a retired account")
	}
	if _, ok := accounts.Capabilities(email); ok {
		t.Fatal("last session left the account capability cache accessible")
	}
	check(other, otherCaps)
	ensure(email, "MOVE")
	fresh, _ := accounts.Snapshot(email)
	if fresh.capabilities == before.capabilities {
		t.Fatal("fresh account lifetime reused its previous cache")
	}
	check(email, initial)
	if accounts.ObserveCapabilities(email, restored.capabilitiesObservedAt, next) {
		t.Fatal("old account lifetime overwrote a newly admitted account")
	}
	check(email, initial)
	if err := accounts.CloseAll(); err != nil {
		t.Fatal(err)
	}
	for _, email := range []string{email, other} {
		if _, ok := accounts.Capabilities(email); ok {
			t.Fatal("shutdown retained account capabilities")
		}
	}
}
