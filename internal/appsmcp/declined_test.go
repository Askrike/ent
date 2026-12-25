package appsmcp

import (
	"strings"
	"testing"
)

func TestDeclinedMessageSendsAdminsToAdminAppsOnlyForAnAppThatIsOff(t *testing.T) {
	off := declinedMessage("Sentry", "https://ent.example/admin/apps?connect=sentry&request=req1")
	if !strings.Contains(off, "Admin → Apps (https://ent.example/admin/apps?connect=sentry)") || strings.Contains(off, "req1") {
		t.Fatalf("an app that is off should point at Admin → Apps without the request id: %s", off)
	}
	on := declinedMessage("Linear", "https://ent.example/api/v1/apps/linear/authorize?request=req2")
	if strings.Contains(on, "http") || strings.Contains(on, "Admin") {
		t.Fatalf("an app that is on should not hand back its one-time connect link: %s", on)
	}
	unknown := declinedMessage("us-tracker", "https://ent.example/admin/apps?request=req3")
	if !strings.Contains(unknown, "ent has no app called us-tracker yet") || !strings.Contains(unknown, "Admin → Apps (https://ent.example/admin/apps)") || strings.Contains(unknown, "turned off") || strings.Contains(unknown, "req3") {
		t.Fatalf("an app ent does not have should be added, not turned on: %s", unknown)
	}
}
