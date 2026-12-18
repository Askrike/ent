package server

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func TestRoutineListMatchesEachRoutineView(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	bob := addUser(t, s, "bob", false)
	aliceToken, bobToken := userToken(t, s, alice), userToken(t, s, bob)
	addSizedSandbox(t, s, alice.ID, "sbalice", "node", api.SandboxStopped)
	addSizedSandbox(t, s, bob.ID, "sbbob", "node", api.SandboxStopped)
	var ids []string
	for _, body := range []string{
		`{"title":"Nightly","prompt":"p","action":"start","place":{"kind":"sandbox","sandbox":"sbalice"},"triggers":[{"kind":"cron","cron":"0 9 * * *"},{"kind":"webhook"}]}`,
		`{"title":"Hourly","prompt":"p","action":"start","place":{"kind":"sandbox","sandbox":"sbalice"},"policy":{"overlap":"skip"},"triggers":[{"kind":"interval","every":"1h"}]}`,
		`{"title":"Manual","prompt":"p","action":"start","place":{"kind":"sandbox","sandbox":"sbalice"}}`,
	} {
		created := callBody(s, "POST", "/api/v1/routines", aliceToken, body)
		if created.Code != http.StatusCreated {
			t.Fatalf("%d %s", created.Code, created.Body)
		}
		ids = append(ids, decode[api.Routine](t, created).ID)
	}
	if created := callBody(s, "POST", "/api/v1/routines", bobToken, `{"title":"Bob","prompt":"p","action":"start","place":{"kind":"sandbox","sandbox":"sbbob"}}`); created.Code != http.StatusCreated {
		t.Fatalf("%d %s", created.Code, created.Body)
	}
	now := time.Now()
	for i, key := range []string{"a", "b", "c"} {
		_, _, err := s.store.AdmitRun(t.Context(), store.Admission{Run: store.RunRecord{ID: "run-" + key, RoutineID: ids[1], TriggerID: "manual", DedupKey: "manual:" + key, Prompt: "p"}, Manual: i == 0, Now: now.Add(time.Duration(i) * time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
	}
	listed := decode[[]api.Routine](t, callBody(s, "GET", "/api/v1/routines", aliceToken, ""))
	if len(listed) != 3 {
		t.Fatalf("listed %d routines", len(listed))
	}
	for _, view := range listed {
		single := callBody(s, "GET", "/api/v1/routines/"+view.ID, aliceToken, "")
		listedJSON, _ := json.Marshal(view)
		singleJSON, _ := json.Marshal(decode[api.Routine](t, single))
		if string(listedJSON) != string(singleJSON) {
			t.Fatalf("list and single differ\nlist   %s\nsingle %s", listedJSON, singleJSON)
		}
	}
	var hourly api.Routine
	for _, view := range listed {
		if view.ID == ids[1] {
			hourly = view
		}
	}
	if hourly.LastRun == nil || hourly.LastRun.ID != "run-a" || hourly.RunsToday != 1 {
		t.Fatalf("hourly %+v last %+v", hourly, hourly.LastRun)
	}
}
