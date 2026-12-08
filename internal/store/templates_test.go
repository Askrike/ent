package store

import (
	"errors"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

func addTestSandbox(t *testing.T, st *Store, rec SandboxRecord) {
	t.Helper()
	rec.CreatedAt = time.Now()
	if rec.State == "" {
		rec.State = api.SandboxStopped
	}
	if err := st.CreateSandbox(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
}

func TestTemplateVersions(t *testing.T) {
	st := openTestStore(t)
	ctx := t.Context()
	addTestSandbox(t, st, SandboxRecord{Sandbox: api.Sandbox{ID: "sbsrc", Name: "web", UserID: "u1", NodeID: "node", Size: "small", CPUs: 2, MemoryMB: 4096, DiskGB: 30}})
	tpl := TemplateRecord{Template: api.Template{ID: "tp1", UserID: "u1", Name: "web-stack", CreatedAt: time.Now()}}
	if err := st.CreateTemplate(ctx, tpl); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateTemplate(ctx, TemplateRecord{Template: api.Template{ID: "tp2", UserID: "u1", Name: "web-stack", CreatedAt: time.Now()}}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("duplicate name for the same user: %v", err)
	}
	if err := st.CreateTemplate(ctx, TemplateRecord{Template: api.Template{ID: "tp3", UserID: "u2", Name: "web-stack", CreatedAt: time.Now()}}); err != nil {
		t.Fatalf("another user could not reuse the name: %v", err)
	}
	got, err := st.Template(ctx, "tp1")
	if err != nil || got.State != api.TemplateFailed || got.Version != 0 {
		t.Fatalf("fresh template %+v %v", got.Template, err)
	}

	addTestSandbox(t, st, SandboxRecord{Sandbox: api.Sandbox{ID: "sbcopy1", Name: "tp1.v1", UserID: "u1", NodeID: "node", Size: "small", CPUs: 2, MemoryMB: 4096, DiskGB: 30, State: api.SandboxCreating}, BackingFor: "tp1"})
	if err := st.BeginTemplateSave(ctx, "tp1", "sbcopy1", "sbsrc", "npm ci"); err != nil {
		t.Fatal(err)
	}
	if err := st.BeginTemplateSave(ctx, "tp1", "sbother", "sbsrc", ""); !errors.Is(err, ErrTemplateBusy) {
		t.Fatalf("a second save while one runs: %v", err)
	}
	got, _ = st.TemplateByName(ctx, "u1", "web-stack")
	if got.State != api.TemplateSaving || got.DiskGB != 30 || got.Setup != "" {
		t.Fatalf("saving template %+v", got.Template)
	}
	if _, err := st.CommitTemplateSave(ctx, "tp1", "sbwrong"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("committed a copy that is not pending: %v", err)
	}
	previous, err := st.CommitTemplateSave(ctx, "tp1", "sbcopy1")
	if err != nil || previous != "" {
		t.Fatalf("commit: %q %v", previous, err)
	}
	got, _ = st.Template(ctx, "tp1")
	if got.State != api.TemplateReady || got.Version != 1 || got.SandboxID != "sbcopy1" || got.Setup != "npm ci" || got.SourceName != "web" || got.CPUs != 2 {
		t.Fatalf("version 1 %+v", got)
	}

	if err := st.BeginTemplateSave(ctx, "tp1", "sbcopy2", "sbsrc", "git pull"); err != nil {
		t.Fatal(err)
	}
	if err := st.FailTemplateSave(ctx, "tp1", "sbcopy2", "disk full"); err != nil {
		t.Fatal(err)
	}
	got, _ = st.Template(ctx, "tp1")
	if got.State != api.TemplateReady || got.Version != 1 || got.SandboxID != "sbcopy1" || got.Setup != "npm ci" || got.Error != "disk full" {
		t.Fatalf("after a failed save %+v", got)
	}

	if err := st.BeginTemplateSave(ctx, "tp1", "sbcopy3", "sbsrc", "git pull"); err != nil {
		t.Fatal(err)
	}
	previous, err = st.CommitTemplateSave(ctx, "tp1", "sbcopy3")
	if err != nil || previous != "sbcopy1" {
		t.Fatalf("second commit: %q %v", previous, err)
	}
	got, _ = st.Template(ctx, "tp1")
	if got.Version != 2 || got.SandboxID != "sbcopy3" || got.Setup != "git pull" || got.Error != "" {
		t.Fatalf("version 2 %+v", got)
	}

	list, err := st.ListTemplates(ctx, "u1")
	if err != nil || len(list) != 1 || list[0].ID != "tp1" {
		t.Fatalf("list %+v %v", list, err)
	}
	if all, _ := st.ListTemplates(ctx, ""); len(all) != 2 {
		t.Fatalf("all templates: %d", len(all))
	}
	if err := st.DeleteUser(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Template(ctx, "tp1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("template outlived its user: %v", err)
	}
}

func TestTemplateCopiesAreMarked(t *testing.T) {
	st := openTestStore(t)
	ctx := t.Context()
	if err := st.CreateTemplate(ctx, TemplateRecord{Template: api.Template{ID: "tp1", UserID: "u1", Name: "base", CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	addTestSandbox(t, st, SandboxRecord{Sandbox: api.Sandbox{ID: "sbcopy", Name: "tp1.v1", UserID: "u1"}, BackingFor: "tp1"})
	addTestSandbox(t, st, SandboxRecord{Sandbox: api.Sandbox{ID: "sbuser", Name: "work", UserID: "u1", TemplateID: "tp1", TemplateVersion: 1, Setup: &api.SandboxSetup{Command: "make", State: api.SetupPending}}})
	copyRec, err := st.Sandbox(ctx, "sbcopy")
	if err != nil || !copyRec.TemplateCopy() || copyRec.Setup != nil {
		t.Fatalf("copy %+v %v", copyRec, err)
	}
	made, err := st.Sandbox(ctx, "work")
	if err != nil || made.TemplateCopy() || made.Template != "base" || made.TemplateVersion != 1 || made.Setup == nil || made.Setup.State != api.SetupPending || made.Setup.Command != "make" {
		t.Fatalf("sandbox from template %+v %v", made, err)
	}
	if claimed, err := st.ClaimSandboxSetup(ctx, "sbuser"); err != nil || !claimed {
		t.Fatalf("claim: %v %v", claimed, err)
	}
	if claimed, _ := st.ClaimSandboxSetup(ctx, "sbuser"); claimed {
		t.Fatal("the setup was claimed twice")
	}
	if err := st.FailInterruptedSetups(ctx, "server restarted"); err != nil {
		t.Fatal(err)
	}
	made, _ = st.Sandbox(ctx, "sbuser")
	if made.Setup.State != api.SetupFailed || made.Setup.Log != "server restarted" {
		t.Fatalf("interrupted setup %+v", made.Setup)
	}
	if err := st.FinishSandboxSetup(ctx, "sbuser", api.SetupDone, "ok"); err != nil {
		t.Fatal(err)
	}
	made, _ = st.Sandbox(ctx, "sbuser")
	if made.Setup.State != api.SetupDone || made.Setup.Log != "ok" {
		t.Fatalf("finished setup %+v", made.Setup)
	}
}

func TestTriggersReferenceTemplates(t *testing.T) {
	st := openTestStore(t)
	ctx := t.Context()
	if err := st.CreateTemplate(ctx, TemplateRecord{Template: api.Template{ID: "tp1", UserID: "u1", Name: "base", CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	tr := testTrigger("tr1", "u1", "qa")
	tr.Target, tr.SandboxID, tr.TemplateID = api.TriggerTargetTemplate, "", "tp1"
	if err := st.CreateTrigger(ctx, tr, "hash"); err != nil {
		t.Fatal(err)
	}
	got, err := st.Trigger(ctx, "tr1")
	if err != nil || got.TemplateID != "tp1" || got.TemplateName != "base" {
		t.Fatalf("trigger %+v %v", got, err)
	}
	if names, err := st.TemplateTriggers(ctx, "tp1"); err != nil || len(names) != 1 || names[0] != "qa" {
		t.Fatalf("triggers using the template: %v %v", names, err)
	}
	run := TriggerRunRecord{TriggerRun: api.TriggerRun{ID: "run1", TriggerID: "tr1", Status: api.TriggerRunStarting, CreatedAt: time.Now()}}
	if err := st.CreateTriggerRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	run.TemplateVersion = 3
	if err := st.UpdateTriggerRun(ctx, run.TriggerRun); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.TriggerRun(ctx, "run1"); got.TemplateVersion != 3 {
		t.Fatalf("run version %d", got.TemplateVersion)
	}
}
