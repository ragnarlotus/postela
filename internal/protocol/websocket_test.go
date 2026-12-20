package protocol

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestParseClientRequest(t *testing.T) {
	for _,tc := range []struct {
		name, body, operation, params string
		invalid bool
	}{
		{"omitted",`{"type":"request","operation":"logout"}`,"logout","",false},
		{"empty object",`{"type":"request","operation":"logout","params":{}}`,"logout","{}",false},
		{"preserve raw values",`{"type":"request","operation":"search","params":{"folders":["INBOX"],"id":9007199254740993}}`,"search",`{"folders":["INBOX"],"id":9007199254740993}`,false},
		{"unknown operation left for dispatch",`{"type":"request","operation":"UNRECOGNIZED","params":null}`,"UNRECOGNIZED","",true},
		{"null",`{"type":"request","operation":"logout","params":null}`,"logout","",true},
		{"array",`{"type":"request","operation":"search","params":[]}`,"search","",true},
		{"string",`{"type":"request","operation":"search","params":"x"}`,"search","",true},
		{"number",`{"type":"request","operation":"search","params":1}`,"search","",true},
		{"boolean",`{"type":"request","operation":"search","params":false}`,"search","",true},
		{"repeated params",`{"type":"request","operation":"search","params":{},"params":{}}`,"search","",true},
	} {
		t.Run(tc.name,func(t *testing.T){
			got,failure:=ParseClientMessage([]byte(tc.body))
			if failure!=nil || got.Context!=nil || got.Request==nil {
				t.Fatalf("request parser rejected identifiable operation: %+v %+v",got,failure)
			}
			if got.Request.Operation!=tc.operation || string(got.Request.Params)!=tc.params || got.Request.InvalidParams!=tc.invalid {
				t.Fatalf("incorrect request: %+v",got.Request)
			}
		})
	}
}

func TestParseContextReplacement(t *testing.T) {
	for _,tc := range []struct{body string;want ContextFlags}{
		{`{"type":"context","data":null}`,ContextFlags{}},
		{`{"type":"context","data":{"folder_tree":false,"folder_list":false,"quota":false}}`,ContextFlags{}},
		{`{"type":"context","data":{"folder_tree":true,"folder_list":true,"quota":false}}`,ContextFlags{FolderTree:true,FolderList:true}},
		{`{"type":"context","data":{"quota":true,"folder_list":false,"folder_tree":true}}`,ContextFlags{FolderTree:true,Quota:true}},
	} {
		got,failure:=ParseClientMessage([]byte(tc.body))
		if failure!=nil || got.Request!=nil || got.Context==nil || *got.Context!=tc.want {
			t.Fatalf("incorrect context replacement: %+v %+v",got,failure)
		}
	}
}

func TestParseClientMessageFailures(t *testing.T) {
	for _,tc := range []struct{body,code string}{
		{"","invalid-json"},
		{`{"type":"request"`,"invalid-json"},
		{`{} {}`,"invalid-json"},
		{string([]byte{'"',0xff,'"'}),"invalid-json"},
		{`[]`,"invalid-message-type"},
		{`null`,"invalid-message-type"},
		{`true`,"invalid-message-type"},
		{`{}`,"invalid-message-type"},
		{`{"type":null}`,"invalid-message-type"},
		{`{"type":1}`,"invalid-message-type"},
		{`{"type":"response"}`,"invalid-message-type"},
		{`{"Type":"request","operation":"logout"}`,"invalid-message-type"},
		{`{"type":"context","type":"request","operation":"logout"}`,"invalid-message-type"},
		{`{"type":"request"}`,"missing-operation"},
		{`{"type":"request","operation":null}`,"missing-operation"},
		{`{"type":"request","operation":123}`,"missing-operation"},
		{`{"type":"request","operation":""}`,"missing-operation"},
		{`{"type":"request","operation":"logout","operation":"search"}`,"missing-operation"},
		{`{"type":"context"}`,"invalid-context"},
		{`{"type":"context","data":[]}`,"invalid-context"},
		{`{"type":"context","data":false}`,"invalid-context"},
		{`{"type":"context","data":{}}`,"invalid-context"},
		{`{"type":"context","data":{"folder_tree":true,"folder_list":false}}`,"invalid-context"},
		{`{"type":"context","data":{"folder_tree":true,"folder_list":false,"other":true}}`,"invalid-context"},
		{`{"type":"context","data":{"folder_tree":true,"folder_list":false,"quota":true,"extra":false}}`,"invalid-context"},
		{`{"type":"context","data":{"folder_tree":true,"folder_list":false,"quota":null}}`,"invalid-context"},
		{`{"type":"context","data":{"folder_tree":true,"folder_list":"false","quota":true}}`,"invalid-context"},
		{`{"type":"context","data":{"folder_tree":true,"folder_tree":false,"folder_list":true,"quota":false}}`,"invalid-context"},
		{`{"type":"context","data":null,"data":null}`,"invalid-context"},
	} {
		got,failure:=ParseClientMessage([]byte(tc.body))
		if !reflect.DeepEqual(got,ClientMessage{}) || failure==nil {
			t.Fatalf("invalid message accepted: %q %+v",tc.body,got)
		}
		raw,err:=json.Marshal(failure)
		if err!=nil || string(raw)!=`{"type":"error","code":"`+tc.code+`"}` {
			t.Fatalf("invalid message %q: %s (%v)",tc.body,raw,err)
		}
	}
}

func TestWebSocketResponseEnvelopes(t *testing.T) {
	for _,tc:=range []struct{message any;want string}{
		{NewResponse("logout",Result{Type:"success"}),`{"type":"response","operation":"logout","result":{"type":"success"}}`},
		{NewResponse("get_folder_tree",Result{Type:"success",Data:[]string{}}),`{"type":"response","operation":"get_folder_tree","result":{"type":"success","data":[]}}`},
		{ErrorResponse("unknown","unknown-operation"),`{"type":"response","operation":"unknown","result":{"type":"error","code":"unknown-operation"}}`},
		{ErrorResponse("get_folder_messages","invalid-params"),`{"type":"response","operation":"get_folder_messages","result":{"type":"error","code":"invalid-params"}}`},
		{NewResponse("search",Result{Type:"warning",Code:ResultCodes{"search-incomplete"},Data:map[string]int{"total_results":0}}),`{"type":"response","operation":"search","result":{"type":"warning","code":"search-incomplete","data":{"total_results":0}}}`},
		{NewResponse("operation",Result{Type:"warning",Code:ResultCodes{"first","second"}}),`{"type":"response","operation":"operation","result":{"type":"warning","code":["first","second"]}}`},
		{NewResponse("operation",Result{Type:"error",Code:ResultCodes{"first","second"}}),`{"type":"response","operation":"operation","result":{"type":"error","code":["first","second"]}}`},
		{Notification{Type:"warning",Code:"special-folder-unavailable",Data:map[string][]string{"roles":{"archive"}}},`{"type":"warning","code":"special-folder-unavailable","data":{"roles":["archive"]}}`},
	} {
		raw,err:=json.Marshal(tc.message)
		if err!=nil || string(raw)!=tc.want {
			t.Fatalf("incorrect envelope: %s (%v); want %s",raw,err,tc.want)
		}
	}
}
