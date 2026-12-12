package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDetectedTimezoneNeverGuessesUTCOrOverridesAChoice(t *testing.T) {
	s := newTestServer(t)
	u := addUser(t, s, "zoned", false)
	put := func(body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		s.handleSetTimezone(rec, withUser(httptest.NewRequest(http.MethodPut, "/api/v1/me/timezone", strings.NewReader(body)), u))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("%s got %d %s", body, rec.Code, rec.Body)
		}
	}
	zone := func() string {
		t.Helper()
		got, err := s.store.User(t.Context(), u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.Timezone
	}

	put(`{"timezone":"Etc/UTC","detected":true}`)
	if zone() != "" || s.userZoneKnown(t.Context(), u.ID) {
		t.Fatalf("a browser in UTC set the zone to %q", zone())
	}
	put(`{"timezone":"Europe/Stockholm","detected":true}`)
	if zone() != "Europe/Stockholm" {
		t.Fatalf("detected zone not saved: %q", zone())
	}
	put(`{"timezone":"America/New_York","detected":true}`)
	if zone() != "Europe/Stockholm" {
		t.Fatalf("a second browser replaced the zone with %q", zone())
	}
	put(`{"timezone":"UTC"}`)
	if zone() != "UTC" || !s.userZoneKnown(t.Context(), u.ID) {
		t.Fatalf("an explicit UTC choice was not kept: %q", zone())
	}
	put(`{"timezone":"Asia/Tokyo","detected":true}`)
	if zone() != "UTC" {
		t.Fatalf("detection replaced an explicit choice with %q", zone())
	}
}
