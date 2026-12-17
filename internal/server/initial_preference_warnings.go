package server

import (
	"encoding/json"

	"github.com/ragnarlotus/postela/internal/session"
)

// enqueueInitialPreferenceWarnings submits the login diagnostics through the
// same bounded queue as every other asynchronous notification. They are
// consumed once; a failed connection does not replay old warning payloads.
func enqueueInitialPreferenceWarnings(queue *outboundQueue, diagnostics session.InitialPreferenceDiagnostics) error {
	if diagnostics.PageSizeUnavailable {
		if queue.enqueue([]byte(`{"type":"warning","code":"page-size-unavailable"}`)) != outboundAccepted {
			return nil
		}
	}
	if len(diagnostics.UnavailableSpecialFolders) != 0 {
		message := struct {
			Type string `json:"type"`
			Code string `json:"code"`
			Data struct {
				Roles []string `json:"roles"`
			} `json:"data"`
		}{Type:"warning",Code:"special-folder-unavailable"}
		message.Data.Roles = diagnostics.UnavailableSpecialFolders
		body,err:=json.Marshal(message)
		if err!=nil {return err}
		queue.enqueue(body)
	}
	return nil
}
