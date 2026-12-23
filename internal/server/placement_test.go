package server

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

var allFeatures = []string{api.FeatureFork, api.FeatureTemplate, api.FeatureMove}

func registerWorker(t *testing.T, s *Server, id, group string, memoryMB int, features ...string) {
	t.Helper()
	ctx := t.Context()
	info := api.NodeInfo{CPUs: 8, MemoryMB: memoryMB, KVM: true, Features: features}
	if err := s.store.CreateNode(ctx, api.Node{ID: id, Name: "worker-" + id, Group: group, State: api.NodeOnline, Info: info, CreatedAt: time.Now()}, "hash-"+id); err != nil {
		t.Fatal(err)
	}
	stats := api.NodeStats{DiskFreeGB: 500}
	image := api.ImageStatus{State: api.ImageReady}
	if err := s.store.UpdateNodeRuntime(ctx, id, nil, &stats, &image, ""); err != nil {
		t.Fatal(err)
	}
}

func placedSandbox(t *testing.T, s *Server, nodeID string, state api.SandboxState, memoryMB int) store.SandboxRecord {
	t.Helper()
	owner := addUser(t, s, "owner-"+randomID(4), false)
	rec := store.SandboxRecord{Sandbox: api.Sandbox{
		ID: "sb" + randomID(10), Name: "sb-" + randomID(6), NodeID: nodeID, State: state,
		Size: "custom", CPUs: 2, MemoryMB: memoryMB, DiskGB: 20, UserID: owner.ID, CreatedAt: time.Now().UTC(),
	}}
	if err := s.store.CreateSandbox(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	stored, err := s.store.Sandbox(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

type movingWorker struct {
	requests chan api.WorkerMessage
	imported chan api.SandboxSpec
}

func attachMovingWorker(t *testing.T, s *Server, nodeID string) *movingWorker {
	t.Helper()
	c, sess, ctrl := connectWorker(t, s, nodeID)
	mw := &movingWorker{requests: make(chan api.WorkerMessage, 8), imported: make(chan api.SandboxSpec, 8)}
	go func() {
		for {
			var m api.WorkerMessage
			if agentproto.ReadJSONLine(ctrl, &m) != nil {
				return
			}
			mw.requests <- m
			go s.handleWorkerMessage(c, api.WorkerMessage{ID: m.ID, Type: api.MsgResult})
		}
	}()
	go func() {
		for {
			stream, err := sess.Accept()
			if err != nil {
				return
			}
			go mw.serve(stream)
		}
	}()
	return mw
}

func (mw *movingWorker) serve(stream net.Conn) {
	defer stream.Close()
	r := bufio.NewReader(stream)
	var hdr api.StreamHeader
	if agentproto.ReadJSONLine(r, &hdr) != nil {
		return
	}
	switch {
	case hdr.Export != "":
		agentproto.WriteJSONLine(stream, api.WorkerMessage{Type: api.MsgResult})
		stream.Write([]byte("disk of " + hdr.Export + "\n"))
	case hdr.Import != nil:
		source := cmp.Or(hdr.Import.From, hdr.Import.ID)
		line, err := r.ReadString('\n')
		if err != nil || line != "disk of "+source+"\n" {
			agentproto.WriteJSONLine(stream, api.WorkerMessage{Type: api.MsgResult, Error: "unexpected disk " + line})
			return
		}
		mw.imported <- *hdr.Import
		agentproto.WriteJSONLine(stream, api.WorkerMessage{Type: api.MsgResult})
	}
}

func (mw *movingWorker) next(t *testing.T) api.WorkerMessage {
	t.Helper()
	select {
	case m := <-mw.requests:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("the worker got no request")
		return api.WorkerMessage{}
	}
}

func TestScheduleKeepsSandboxesInTheirGroup(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	registerWorker(t, s, "plain", "", 32768, allFeatures...)
	registerWorker(t, s, "gpu", "gpu", 65536, allFeatures...)
	connectWorker(t, s, "plain")
	connectWorker(t, s, "gpu")
	for group, want := range map[string]string{"": "plain", "default": "plain", "gpu": "gpu"} {
		n, err := s.schedule(ctx, api.Sizes[0], inGroup(group))
		if err != nil || n.ID != want {
			t.Fatalf("group %q went to %q (%v), want %q", group, n.ID, err, want)
		}
	}
	if _, err := s.schedule(ctx, api.Sizes[0], inGroup("eu")); err == nil || !strings.Contains(err.Error(), `no workers in group "eu"`) {
		t.Fatalf("an empty group should say so, got %v", err)
	}
	if n, err := s.schedule(ctx, api.Sizes[0], onNode("gpu")); err != nil || n.ID != "gpu" {
		t.Fatalf("naming a worker should reach it in any group, got %q (%v)", n.ID, err)
	}
}

func TestScheduleExplainsWhy(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	if _, err := s.schedule(ctx, api.Sizes[0], inGroup("")); err == nil || !strings.Contains(err.Error(), "no workers") {
		t.Fatalf("expected no-workers error, got %v", err)
	}
	registerWorker(t, s, "a", "", 32768, allFeatures...)
	_, err := s.schedule(ctx, api.Sizes[0], inGroup(""))
	if err == nil || !strings.Contains(err.Error(), "worker-a is offline") {
		t.Fatalf("expected offline reason, got %v", err)
	}
	connectWorker(t, s, "a")
	placedSandbox(t, s, "a", api.SandboxRunning, 30000)
	_, err = s.schedule(ctx, api.Sizes[0], inGroup(""))
	if err == nil || !strings.Contains(err.Error(), "memory free") {
		t.Fatalf("expected a memory reason, got %v", err)
	}
}

func TestStartMovesASandboxWhoseWorkerFilledUp(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	registerWorker(t, s, "full", "", 16384, allFeatures...)
	registerWorker(t, s, "roomy", "", 32768, allFeatures...)
	registerWorker(t, s, "elsewhere", "gpu", 65536, allFeatures...)
	from := attachMovingWorker(t, s, "full")
	to := attachMovingWorker(t, s, "roomy")
	attachMovingWorker(t, s, "elsewhere")
	placedSandbox(t, s, "full", api.SandboxRunning, 12288)
	stopped := placedSandbox(t, s, "full", api.SandboxStopped, 8192)

	started, ok, err := s.startSandbox(ctx, stopped)
	if err != nil || !ok || started.State != api.SandboxMoving {
		t.Fatalf("start should move the sandbox first, got %s, %v, %v", started.State, ok, err)
	}
	select {
	case spec := <-to.imported:
		if spec.ID != stopped.ID {
			t.Fatalf("imported %s, want %s", spec.ID, stopped.ID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the roomy worker never received the disk")
	}
	if m := from.next(t); m.Type != api.MsgDeleteSandbox {
		t.Fatalf("the old worker got %s, want a delete of the old copy", m.Type)
	}
	m := to.next(t)
	var ref api.SandboxRef
	json.Unmarshal(m.Payload, &ref)
	if m.Type != api.MsgStartSandbox || ref.ID != stopped.ID || ref.Name != stopped.Name {
		t.Fatalf("the new worker got %s for %s (%q), want a start with the sandbox's name", m.Type, ref.ID, ref.Name)
	}
	moved, _ := s.store.Sandbox(ctx, stopped.ID)
	if moved.NodeID != "roomy" {
		t.Fatalf("the sandbox is recorded on %s, want roomy", moved.NodeID)
	}
}

func TestStartRefusesWhenNoWorkerInTheGroupHasRoom(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "full", "", 16384, allFeatures...)
	registerWorker(t, s, "gpu", "gpu", 65536, allFeatures...)
	connectWorker(t, s, "full")
	connectWorker(t, s, "gpu")
	placedSandbox(t, s, "full", api.SandboxRunning, 12288)
	stopped := placedSandbox(t, s, "full", api.SandboxStopped, 8192)
	_, _, err := s.startSandbox(t.Context(), stopped)
	if err == nil || !strings.Contains(err.Error(), "memory free") || !strings.Contains(err.Error(), `no workers in group "default"`) {
		t.Fatalf("expected an explanation of both problems, got %v", err)
	}
	rec, _ := s.store.Sandbox(t.Context(), stopped.ID)
	if rec.State != api.SandboxStopped {
		t.Fatalf("the sandbox should stay stopped, it is %s", rec.State)
	}
}

func TestMoveRefusesTheSameWorker(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "a", "", 32768, allFeatures...)
	connectWorker(t, s, "a")
	rec := placedSandbox(t, s, "a", api.SandboxRunning, 4096)
	if _, err := s.elsewhere(t.Context(), rec, sizeOf(rec), "worker-a"); err == nil || !strings.Contains(err.Error(), "already on") {
		t.Fatalf("moving onto the same worker should be refused, got %v", err)
	}
}

func TestForkOfAStoppedSandboxLandsOnAnotherWorkerWhenItsOwnIsFull(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	registerWorker(t, s, "full", "", 16384, allFeatures...)
	registerWorker(t, s, "roomy", "", 32768, allFeatures...)
	attachMovingWorker(t, s, "full")
	to := attachMovingWorker(t, s, "roomy")
	placedSandbox(t, s, "full", api.SandboxRunning, 12288)
	src := placedSandbox(t, s, "full", api.SandboxStopped, 8192)
	owner := addUser(t, s, "forker", false)

	fork, err := s.forkSandbox(ctx, src, "the-fork", owner, "")
	if err != nil || fork.NodeID != "roomy" {
		t.Fatalf("the fork went to %q (%v), want roomy", fork.NodeID, err)
	}
	select {
	case spec := <-to.imported:
		if spec.ID != fork.ID || spec.From != src.ID {
			t.Fatalf("imported %+v, want %s from %s", spec, fork.ID, src.ID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the roomy worker never received the disk")
	}
	if m := to.next(t); m.Type != api.MsgStartSandbox {
		t.Fatalf("the fork was not started, the worker got %s", m.Type)
	}
	if rec, _ := s.store.Sandbox(ctx, src.ID); rec.NodeID != "full" {
		t.Fatalf("the source moved to %s; a fork must leave it in place", rec.NodeID)
	}
}

func TestForkOfARunningSandboxOnAFullWorkerSaysToStopItWhenAnotherWorkerHasRoom(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	registerWorker(t, s, "full", "", 16384, allFeatures...)
	registerWorker(t, s, "roomy", "", 32768, allFeatures...)
	attachMovingWorker(t, s, "full")
	attachMovingWorker(t, s, "roomy")
	placedSandbox(t, s, "full", api.SandboxRunning, 8192)
	src := placedSandbox(t, s, "full", api.SandboxRunning, 4096)
	owner := addUser(t, s, "forker", false)

	_, err := s.forkSandbox(ctx, src, "the-fork", owner, "")
	if err == nil {
		t.Fatal("a fork of a running sandbox left its full worker")
	}
	want := "a copy of running " + src.Name + " needs 4 GB of memory and a 20 GB disk on its own worker, and worker-full has 1639 MB memory free. Stop " + src.Name + " and fork it again to copy it to worker-roomy, which has room"
	if err.Error() != want {
		t.Fatalf("got %q\nwant %q", err.Error(), want)
	}
}

func TestAWorkerNameThatDoesNotExistIsNamedAsSuch(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "full", "", 16384, allFeatures...)
	connectWorker(t, s, "full")
	_, err := s.schedule(t.Context(), api.Sizes[0], onNode("nope"))
	if err == nil || err.Error() != `there is no worker named "nope"; ent worker ls lists them` {
		t.Fatalf("got %v", err)
	}
}

func TestStartWithNoRoomAnywhereNamesEachWorkersShortfall(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "full", "", 16384, allFeatures...)
	registerWorker(t, s, "other", "", 16384, allFeatures...)
	connectWorker(t, s, "full")
	connectWorker(t, s, "other")
	placedSandbox(t, s, "full", api.SandboxRunning, 12288)
	placedSandbox(t, s, "other", api.SandboxRunning, 12288)
	stopped := placedSandbox(t, s, "full", api.SandboxStopped, 8192)
	_, _, err := s.startSandbox(t.Context(), stopped)
	want := "no worker has room to start " + stopped.Name + ": worker-full has 1639 MB memory free; worker-other has 1639 MB memory free"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v\nwant %s", err, want)
	}
}

func TestASandboxShowsHowMuchOfItsDiskHasBeenCopied(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "from", "", 16384, allFeatures...)
	rec := placedSandbox(t, s, "from", api.SandboxMoving, 2048)
	copied := new(atomic.Int64)
	s.diskCopies.Store(rec.ID, copied)
	w := countingWriter{w: io.Discard, n: copied}
	w.Write(make([]byte, 3<<20))
	if got := s.sandboxView(rec).CopiedBytes; got != 3<<20 {
		t.Fatalf("copied %d bytes, want %d", got, 3<<20)
	}
	s.diskCopies.Delete(rec.ID)
	if got := s.sandboxView(rec).CopiedBytes; got != 0 {
		t.Fatalf("a finished copy still shows %d bytes", got)
	}
}

func TestForkOfAStoppedSandboxWithNoRoomAnywhereNamesEveryWorkersShortfall(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	registerWorker(t, s, "full", "", 16384, allFeatures...)
	registerWorker(t, s, "other", "", 16384, allFeatures...)
	attachMovingWorker(t, s, "full")
	attachMovingWorker(t, s, "other")
	placedSandbox(t, s, "full", api.SandboxRunning, 12288)
	placedSandbox(t, s, "other", api.SandboxRunning, 12288)
	src := placedSandbox(t, s, "full", api.SandboxStopped, 4096)
	owner := addUser(t, s, "forker", false)

	_, err := s.forkSandbox(ctx, src, "the-fork", owner, "")
	if err == nil {
		t.Fatal("a fork found room that is not there")
	}
	want := "no worker has room for a copy of " + src.Name + ", which needs 4 GB of memory and a 20 GB disk: worker-full has 1639 MB memory free; worker-other has 1639 MB memory free"
	if err.Error() != want {
		t.Fatalf("got %q\nwant %q", err.Error(), want)
	}
}

func TestAFullPickedWorkerPointsToTheWorkerThatHasRoom(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	registerWorker(t, s, "full", "", 16384, allFeatures...)
	registerWorker(t, s, "roomy", "", 32768, allFeatures...)
	connectWorker(t, s, "full")
	connectWorker(t, s, "roomy")
	placedSandbox(t, s, "full", api.SandboxRunning, 12288)
	want := api.Size{CPUs: 1, MemoryMB: 4096, DiskGB: 20}
	at := onNode("worker-full")
	_, err := s.schedule(ctx, want, at)
	if err == nil {
		t.Fatal("a full worker took the sandbox")
	}
	got := s.pinnedWorkerProblem(ctx, err, want, "", at)
	if got != "the worker you picked cannot take this sandbox: worker-full has 1639 MB memory free. worker-roomy has room: pick it, or let ent choose the worker" {
		t.Fatalf("got %q", got)
	}
	if got := s.pinnedWorkerProblem(ctx, err, want, "", inGroup("")); got != err.Error() {
		t.Fatalf("without a picked worker got %q", got)
	}
}

func TestASandboxFromATemplateOnAFullWorkerGoesToAWorkerWithRoom(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "full", "", 16384, allFeatures...)
	registerWorker(t, s, "roomy", "", 32768, allFeatures...)
	attachMovingWorker(t, s, "full")
	attachMovingWorker(t, s, "roomy")
	placedSandbox(t, s, "full", api.SandboxRunning, 12288)
	backing := placedSandbox(t, s, "full", api.SandboxStopped, 4096)
	tpl := store.TemplateRecord{}
	tpl.Name = "web-base"
	node, err := s.placeCopy(t.Context(), sandboxCopy{src: backing, size: sizeOf(backing), template: &tpl})
	if err != nil {
		t.Fatalf("a template copy did not leave its full worker: %v", err)
	}
	if node.Name != "worker-roomy" {
		t.Fatalf("placed on %s", node.Name)
	}
}
