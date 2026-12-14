package folders

import (
	"encoding/json"
	"reflect"
	"testing"

	wireimap "github.com/kiliant/go-imap"
	"github.com/ragnarlotus/postela/internal/config"
)

func mailbox(name string, attrs ...wireimap.MailboxAttr) *wireimap.ListData {
	return &wireimap.ListData{Mailbox: name, Attrs: attrs}
}

func namePointer(name string) *string {
	return &name
}

func assertMappings(t *testing.T, result SpecialFolderResolution, expected string) {
	t.Helper()
	var want, got map[string]*string
	if err := json.Unmarshal([]byte(expected), &want); err != nil {
		t.Fatal(err)
	}
	got = result.Mappings
	if !reflect.DeepEqual(got, want) {
		raw, _ := json.Marshal(got)
		t.Fatalf("effective special folders = %s; want %s", raw, expected)
	}
}

func TestResolveSpecialFoldersPrecedence(t *testing.T) {
	global := config.SpecialFolders{Sent:namePointer("Global Sent"), Drafts:namePointer("Global Drafts"), Trash:namePointer("Global Trash")}
	domain := config.SpecialFolders{Sent:namePointer("Domain Sent"), Trash:namePointer("Domain Trash")}
	stored := json.RawMessage(`{"sent":"User Sent","trash":null}`)
	inventory := []*wireimap.ListData{
		mailbox("Global Sent"), mailbox("Global Drafts"), mailbox("Global Trash"),
		mailbox("Domain Sent"), mailbox("Domain Trash"), mailbox("User Sent"),
		mailbox("Auto Sent", `\Sent`), mailbox("Auto Drafts", `\Drafts`),
		mailbox("Auto Trash", `\Trash`), mailbox("Junk Folder", `\jUnK`),
		mailbox("Archive"), // conventional name alone is not a role attribute
	}
	result, err := ResolveSpecialFolders(global, domain, stored, inventory)
	if err != nil {
		t.Fatal(err)
	}
	assertMappings(t, result, `{"sent":"User Sent","drafts":"Global Drafts","trash":null,"junk":"Junk Folder","archive":null}`)
	if !reflect.DeepEqual(result.UnavailableRoles, []string{"trash","archive"}) || len(result.ConflictingRoles) != 0 {
		t.Fatal("incorrect unavailable roles or unexpected conflicts")
	}

	result, err = ResolveSpecialFolders(global, domain, nil, inventory)
	if err != nil {
		t.Fatal(err)
	}
	assertMappings(t, result, `{"sent":"Domain Sent","drafts":"Global Drafts","trash":"Domain Trash","junk":"Junk Folder","archive":null}`)
	*result.Mappings["sent"] = "changed"
	if *domain.Sent != "Domain Sent" {
		t.Fatal("result modified configuration")
	}
	if string(stored) != `{"sent":"User Sent","trash":null}` {
		t.Fatal("stored override modified")
	}
}

func TestResolveSpecialFoldersUnavailableExplicitMapping(t *testing.T) {
	global := config.SpecialFolders{Sent:namePointer("Global Sent"), Drafts:namePointer("Global Drafts")}
	domain := config.SpecialFolders{Drafts:namePointer("Missing Drafts")}
	stored := json.RawMessage(`{"sent":"missing sent","trash":"Trash Container","junk":"Deleted Junk"}`)
	inventory := []*wireimap.ListData{
		mailbox("Global Sent", `\Sent`), mailbox("Global Drafts", `\Drafts`),
		mailbox("Missing Sent"), // case must match exactly
		mailbox("Trash Container", `\Noselect`, `\Trash`),
		mailbox("Deleted Junk", `\NonExistent`),
		mailbox("Auto Trash", `\Trash`), mailbox("Auto Junk", `\Junk`),
		mailbox("Archive Folder", `\Archive`),
	}
	result, err := ResolveSpecialFolders(global, domain, stored, inventory)
	if err != nil {
		t.Fatal(err)
	}
	assertMappings(t, result, `{"sent":null,"drafts":null,"trash":null,"junk":null,"archive":"Archive Folder"}`)
	if !reflect.DeepEqual(result.UnavailableRoles, []string{"sent","drafts","trash","junk"}) {
		t.Fatal("unavailable explicit mapping was not reported")
	}
}

func TestResolveSpecialFoldersDiscovery(t *testing.T) {
	inventory := []*wireimap.ListData{
		mailbox("inbox", `\Sent`),
		mailbox("INBOX.Child", `\Sent`),
		mailbox("Draft A", `\Drafts`), mailbox("Draft B", `\Drafts`),
		mailbox("Trash", `\Trash`), mailbox("Trash", `\Trash`),
		mailbox("Junk", `\Junk`, `\Noselect`),
		mailbox("Archive", `\Archive`, `\NonExistent`),
	}
	result, err := ResolveSpecialFolders(config.SpecialFolders{}, config.SpecialFolders{}, nil, inventory)
	if err != nil {
		t.Fatal(err)
	}
	assertMappings(t, result, `{"sent":"INBOX.Child","drafts":null,"trash":"Trash","junk":null,"archive":null}`)
	if !reflect.DeepEqual(result.UnavailableRoles, []string{"drafts","junk","archive"}) {
		t.Fatal("ambiguous or ineligible mailbox not reported")
	}
}

func TestResolveSpecialFoldersConflicts(t *testing.T) {
	inventory := []*wireimap.ListData{
		mailbox("Both", `\Sent`, `\Drafts`),
		mailbox("Archive", `\Archive`),
	}
	for _, tc := range []struct {
		stored, expected string
	}{
		{"", `{"sent":null,"drafts":null,"trash":null,"junk":null,"archive":"Archive"}`},
		{`{"sent":"Both"}`, `{"sent":"Both","drafts":null,"trash":null,"junk":null,"archive":"Archive"}`},
		{`{"sent":"Both","drafts":"Both"}`, `{"sent":null,"drafts":null,"trash":null,"junk":null,"archive":"Archive"}`},
	} {
		result, err := ResolveSpecialFolders(config.SpecialFolders{}, config.SpecialFolders{}, json.RawMessage(tc.stored), inventory)
		if err != nil {
			t.Fatal(err)
		}
		assertMappings(t, result, tc.expected)
		if !reflect.DeepEqual(result.ConflictingRoles, []string{"sent","drafts"}) {
			t.Fatal("duplicate assignment not reported")
		}
	}
}

func TestResolveSpecialFoldersInvalidStoredObject(t *testing.T) {
	for _, value := range []string{"null","[]",`{"other":"Folder"}`,`{"sent":""}`,`{"sent":"Inbox"}`,`{"trash":12}`} {
		if _, err := ResolveSpecialFolders(config.SpecialFolders{}, config.SpecialFolders{}, json.RawMessage(value), nil); err == nil {
			t.Fatal("invalid stored mapping accepted")
		}
	}
}
