package server

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/ragnarlotus/postela/internal/protocol"
)

func TestSessionCapabilities(t *testing.T) {
	cfg := testLoginConfig()
	requested := protocol.SortPreference{By: "sender_name", Direction: "asc"}
	for _, tc := range []struct {
		name string
		caps map[string]bool
		options []string
		sort *protocol.SortPreference
		thread, move, permanent bool
	}{
		{"all", map[string]bool{"SORT":true,"SORT=DISPLAY":true,"THREAD=REFS":true,"MOVE":true,"UIDPLUS":true},
			[]string{"date","sender_name","sender_email","subject"}, &protocol.SortPreference{By:"sender_name",Direction:"asc"}, true,true,true},
		{"native sort only", map[string]bool{"SORT":true,"UIDPLUS":true},
			[]string{"date","sender_email","subject"}, &protocol.SortPreference{By:"sender_email",Direction:"asc"}, false,true,true},
		{"move only", map[string]bool{"MOVE":true}, []string{}, nil, false,true,false},
		{"no usable sort", map[string]bool{"SORT=DISPLAY":true,"ESORT":true,"THREAD=REFERENCES":true}, []string{}, nil, false,false,false},
		{"thread without sort", map[string]bool{"THREAD=REFS":true}, []string{}, nil, true,false,false},
		{"empty", nil, []string{}, nil, false,false,false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := sessionCapabilities(cfg, tc.caps, requested)
			if !reflect.DeepEqual(got.MessagesList.Sort.Options, tc.options) ||
				!reflect.DeepEqual(got.MessagesList.Sort.Default, tc.sort) ||
				got.MessagesList.Threading != tc.thread ||
				got.Messages.Move != tc.move || got.Messages.PermanentDelete != tc.permanent {
				t.Fatal("incorrect effective listing or message capabilities")
			}
			if !reflect.DeepEqual(got.MessagesSearch.Sort.Options, []string{"date","folder","sender_name","sender_email","subject"}) ||
				!reflect.DeepEqual(got.MessagesSearch.Sort.Default, &protocol.SortPreference{By:"folder",Direction:"asc"}) {
				t.Fatal("search options incorrectly depend on IMAP extensions")
			}
			if got.Folders != (protocol.FolderCapabilities{Create:true,Rename:true,Move:true,Delete:true,DeleteNonempty:true,DeleteRecursive:false,DeleteSpecial:true}) {
				t.Fatal("folder capabilities do not reflect administrator policies")
			}
			if requested != (protocol.SortPreference{By:"sender_name",Direction:"asc"}) {
				t.Fatal("requested sort was changed")
			}
		})
	}
}

func TestEffectiveListingSort(t *testing.T) {
	for _, tc := range []struct {
		options []string
		requested protocol.SortPreference
		want *protocol.SortPreference
	}{
		{[]string{"date","subject"}, protocol.SortPreference{By:"subject",Direction:"asc"}, &protocol.SortPreference{By:"subject",Direction:"asc"}},
		{[]string{"date","subject"}, protocol.SortPreference{By:"sender_email",Direction:"asc"}, &protocol.SortPreference{By:"date",Direction:"desc"}},
		{[]string{"subject"}, protocol.SortPreference{By:"sender_name",Direction:"asc"}, &protocol.SortPreference{By:"subject",Direction:"desc"}},
		{[]string{}, protocol.SortPreference{By:"date",Direction:"desc"}, nil},
	} {
		if got := effectiveListingSort(tc.options, tc.requested); !reflect.DeepEqual(got,tc.want) {
			t.Fatalf("effective sort = %v; want %v", got, tc.want)
		}
	}
}

func TestSessionCapabilitiesEventContract(t *testing.T) {
	cfg := testLoginConfig()
	caps := sessionCapabilities(cfg, nil, protocol.SortPreference{By:"date",Direction:"desc"})
	const data = `{"messages_list":{"threading":false,"sort":{"options":[],"default":null}},"messages_search":{"sort":{"options":["date","folder","sender_name","sender_email","subject"],"default":{"by":"folder","direction":"asc"}}},"messages":{"move":false,"permanent_delete":false},"folders":{"create":true,"rename":true,"move":true,"delete":true,"delete_nonempty":true,"delete_recursive":false,"delete_special":true}}`
	for _, changed := range []bool{false,true} {
		event := caps.Event(changed)
		wantType := "session_capabilities"
		if changed {
			wantType = "session_capabilities_changed"
		}
		raw, err := json.Marshal(event)
		if err != nil || string(raw) != `{"type":"`+wantType+`","data":`+data+`}` {
			t.Fatalf("unexpected event: %s (%v)", raw, err)
		}
	}
}
