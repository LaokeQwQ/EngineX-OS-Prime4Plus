package webui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"testing"
)

// A request the server refuses carries a stable reason code, never English prose:
// the Console page turns the code into text in the user's language
// (`stemsMgrWhy_<code>` in pkg/webui/index.html), so prose would show up untranslated.
var stemsReasonCode = regexp.MustCompile(`^[a-z]+(_[a-z]+)*$`)

func TestStemsManagerRejectedRequestsCarryReasonCodes(t *testing.T) {
	g := newSMRig(t)
	item := func(uuid string, id int) string { return fmt.Sprintf(`{"libraryUuid":%q,"trackId":%d}`, uuid, id) }
	rawRejected := func(body string) []map[string]any {
		t.Helper()
		w := g.do(smReq("POST", "/api/stems/requests", g.smWithTokens(t, body), ""))
		var resp struct {
			Rejected []map[string]any `json:"rejected"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != 200 {
			t.Fatalf("POST = %d %q (%v)", w.Code, w.Body.String(), err)
		}
		return resp.Rejected
	}
	check := func(what string, got []map[string]any, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: rejected = %+v, want reasons %v", what, got, want)
		}
		for i, w := range want {
			reason, _ := got[i]["reason"].(string)
			if reason != w {
				t.Fatalf("%s: reason[%d] = %q, want the code %q", what, i, reason, w)
			}
			if !stemsReasonCode.MatchString(reason) {
				t.Fatalf("%s: reason %q is not a lower-case code", what, reason)
			}
			// The rejected entry still names the item it is about.
			if _, ok := got[i]["libraryUuid"]; !ok {
				t.Fatalf("%s: rejected entry lost its libraryUuid: %+v", what, got[i])
			}
			if _, ok := got[i]["trackId"]; !ok {
				t.Fatalf("%s: rejected entry lost its trackId: %+v", what, got[i])
			}
		}
	}

	// A library UUID or track id the fresh scan does not know.
	check("unknown library", rawRejected(`{"action":"delete","items":[`+item("00000000-0000-0000-0000-000000000000", 1)+`]}`), "not_identified")
	check("unknown track id", rawRejected(`{"action":"delete","items":[`+item(smUSBUUID, 9999)+`]}`), "not_identified")
	check("no library", rawRejected(`{"action":"delete","items":[{"trackId":1}]}`), "not_identified")

	// The same track again while its first request still waits.
	if code, r := g.post(t, `{"action":"recalculate","items":[`+item(smUSBUUID, 2)+`]}`); code != 200 || len(r.Queued) != 1 || len(r.Rejected) != 0 {
		t.Fatalf("first request = %d %+v", code, r)
	}
	check("queued twice", rawRejected(`{"action":"delete","items":[`+item(smUSBUUID, 2)+`]}`), "already_queued")

	// Twice in one POST, and mixed with an unknown item: each refusal has its own code, in item order.
	check("duplicate inside one POST", rawRejected(`{"action":"delete","items":[`+item(smSDUUID, 1)+`,`+item(smSDUUID, 1)+`]}`), "already_queued")
	check("mixed", rawRejected(`{"action":"delete","items":[`+item(smUSBUUID, 2)+`,`+item(smUSBUUID, 9999)+`]}`), "already_queued", "not_identified")

	// Neighbour: the accepted items of a mixed POST are still queued, once.
	code, r := g.post(t, `{"action":"delete","items":[`+item(smUSBUUID, 3)+`,`+item(smUSBUUID, 9999)+`]}`)
	if code != 200 || len(r.Queued) != 1 || r.Queued[0].TrackID != 3 || len(r.Rejected) != 1 || r.Rejected[0].Reason != "not_identified" {
		t.Fatalf("mixed accept/refuse = %d %+v", code, r)
	}
}
