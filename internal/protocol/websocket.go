package protocol

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"
)

// ClientMessage is a validated incoming envelope. Exactly one of Request
// and Context is non-nil on success. A null context becomes zero flags.
type ClientMessage struct {
	Request *ClientRequest
	Context *ContextFlags
}

// ClientRequest preserves the exact operation name and raw object parameters.
// InvalidParams describes only the envelope: operation-specific validation
// remains the dispatcher/handler's responsibility. The dispatcher must check
// operation recognition first, so an unknown operation never becomes an
// invalid-params response. A nil Params with InvalidParams false is omission.
type ClientRequest struct {
	Operation string
	Params json.RawMessage
	InvalidParams bool
}

// ContextFlags is the complete replacement value for RTSN008. It contains
// neither the current listing parameters nor any pending-update indicators.
type ContextFlags struct {
	FolderTree bool `json:"folder_tree"`
	FolderList bool `json:"folder_list"`
	Quota bool `json:"quota"`
}

// ParseClientMessage distinguishes malformed JSON, unidentifiable message
// types/operations, and invalid context objects according to RTCA027 and
// RTSN008. It never echoes client data in a protocol error. The caller owns
// the transport's message-size limit and authenticated session validation.
func ParseClientMessage(body []byte) (ClientMessage, *Notification) {
	if !utf8.Valid(body) || !json.Valid(body) {
		return ClientMessage{}, &Notification{Type:"error",Code:"invalid-json"}
	}
	fields, repeated, ok := messageObject(body)
	if !ok || repeated["type"] {
		return ClientMessage{}, &Notification{Type:"error",Code:"invalid-message-type"}
	}
	var messageType string
	if err := json.Unmarshal(fields["type"], &messageType); err != nil {
		return ClientMessage{}, &Notification{Type:"error",Code:"invalid-message-type"}
	}
	switch messageType {
	case "request":
		var operation string
		if repeated["operation"] || json.Unmarshal(fields["operation"], &operation) != nil || operation == "" {
			return ClientMessage{}, &Notification{Type:"error",Code:"missing-operation"}
		}
		request := ClientRequest{Operation:operation}
		if params, present := fields["params"]; present {
			// A repeated parameters field is ambiguous, not an instruction
			// to execute one of the proposed parameter objects.
			if repeated["params"] || len(params)==0 || params[0]!='{' {
				request.InvalidParams = true
			} else {
				request.Params = params
			}
		}
		return ClientMessage{Request:&request},nil
	case "context":
		if !repeated["data"] {
			if flags, valid := parseContextFlags(fields["data"]); valid {
				return ClientMessage{Context:&flags},nil
			}
		}
		return ClientMessage{}, &Notification{Type:"error",Code:"invalid-context"}
	default:
		return ClientMessage{}, &Notification{Type:"error",Code:"invalid-message-type"}
	}
}

// messageObject reads exact field names and preserves repeated keys instead
// of permitting encoding/json's last-value-wins object decoding. JSON
// syntax has already been checked by the outer message parser.
func messageObject(data []byte) (map[string]json.RawMessage,map[string]bool,bool) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	start,err := decoder.Token()
	if err!=nil || start!=json.Delim('{') {
		return nil,nil,false
	}
	fields := make(map[string]json.RawMessage)
	var repeated map[string]bool
	for decoder.More() {
		token,err := decoder.Token()
		if err!=nil {return nil,nil,false}
		name,ok := token.(string)
		if !ok {return nil,nil,false}
		var value json.RawMessage
		if err := decoder.Decode(&value);err!=nil {return nil,nil,false}
		if _,exists := fields[name];exists {
			if repeated==nil {repeated=make(map[string]bool)}
			repeated[name]=true
		}
		fields[name]=value
	}
	end,err := decoder.Token()
	if err!=nil || end!=json.Delim('}') {return nil,nil,false}
	return fields,repeated,true
}

func parseContextFlags(data json.RawMessage) (ContextFlags,bool) {
	if string(data)=="null" {
		return ContextFlags{},true
	}
	fields,repeated,ok := messageObject(data)
	if !ok || len(fields)!=3 || len(repeated)!=0 {
		return ContextFlags{},false
	}
	var flags ContextFlags
	for name,destination := range map[string]*bool{
		"folder_tree":&flags.FolderTree,
		"folder_list":&flags.FolderList,
		"quota":&flags.Quota,
	} {
		switch string(fields[name]) {
		case "true": *destination=true
		case "false": *destination=false
		default: return ContextFlags{},false
		}
	}
	return flags,true
}

// Notification is an asynchronous severity notification independent of a
// request. Operation outcomes use Response instead, including warnings and errors.
type Notification struct {
	Type string `json:"type"`
	Code string `json:"code"`
	Data any `json:"data,omitempty"`
}

// ResultCodes implements the RTCA027 union: one code is a JSON string,
// multiple codes are a JSON array, and an empty collection is omitted
// from Result. Codes are stable identifiers, never localized messages.
type ResultCodes []string

func (codes ResultCodes) MarshalJSON() ([]byte,error) {
	if len(codes)==1 {return json.Marshal(codes[0])}
	return json.Marshal([]string(codes))
}

type Result struct {
	Type string `json:"type"`
	Code ResultCodes `json:"code,omitempty"`
	Data any `json:"data,omitempty"`
}

type Response struct {
	Type string `json:"type"`
	Operation string `json:"operation"`
	Result Result `json:"result"`
}

// NewResponse provides the common envelope for every identifiable request.
// Operation handlers supply the documented result severity, codes and data.
func NewResponse(operation string,result Result) Response {
	return Response{Type:"response",Operation:operation,Result:result}
}

func ErrorResponse(operation,code string) Response {
	return NewResponse(operation,Result{Type:"error",Code:ResultCodes{code}})
}
