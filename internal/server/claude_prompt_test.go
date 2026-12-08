package server

import (
	"os"
	"reflect"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
)

const permissionPane = `● Creating empty file second.txt
  ⎿  $ touch /home/user/permdir/second.txt
────────────────────────────────────────
 Bash command
 Create empty file second.txt
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 touch /home/user/permdir/second.txt
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 Do you want to proceed?
 ❯ 1. Yes
   2. Yes, and always allow access to /home/user/permdir from this project
   3. Yes, and switch to auto mode · auto mode handles these prompts for you
   4. No
 Esc to cancel · Tab to amend · ctrl+x r to report unwanted prompt
`

const questionPane = `────────────────────────────────────────
←  ☐ Fruit  ☐ Toppings  ✔ Submit  →
Which fruit do you want?
❯ 1. Apple
     Apple
  2. Banana
     Banana
  3. Cherry
     Cherry
  4. Type something.
────────────────────────────────────────
  5. Chat about this
Enter to select · Tab/Arrow keys to navigate · Esc to cancel
`

func TestParsePromptPermission(t *testing.T) {
	got := parsePrompt(permissionPane)
	want := api.SessionPrompt{
		Title:    "Bash command\nCreate empty file second.txt",
		Body:     []string{"touch /home/user/permdir/second.txt"},
		Question: "Do you want to proceed?",
		Options: []api.SessionPromptOption{
			{Key: "1", Label: "Yes", Keys: []string{"1"}, Selected: true},
			{Key: "2", Label: "Yes, and always allow access to /home/user/permdir from this project", Keys: []string{"2"}},
			{Key: "3", Label: "Yes, and switch to auto mode · auto mode handles these prompts for you", Keys: []string{"3"}},
			{Key: "4", Label: "No", Keys: []string{"4"}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestParsePromptQuestionKeepsOptionsAcrossDescriptions(t *testing.T) {
	got := parsePrompt(questionPane)
	if got.Question != "Which fruit do you want?" {
		t.Fatalf("question %q", got.Question)
	}
	labels := []string{}
	for _, option := range got.Options {
		labels = append(labels, option.Key+":"+option.Label)
	}
	want := []string{"1:Apple", "2:Banana", "3:Cherry", "4:Type something.", "5:Chat about this"}
	if !reflect.DeepEqual(labels, want) {
		t.Fatalf("got %v", labels)
	}
}

func TestParsePromptIgnoresNumberedListsWithoutFooter(t *testing.T) {
	pane := "Here are the steps:\n1. install\n2. build\n3. run\n\n❯ \n"
	if got := parsePrompt(pane); len(got.Options) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestParsePromptUsesTheLastNumberedRun(t *testing.T) {
	pane := "1. old\n2. older\n\nDo it?\n ❯ 1. Yes\n   2. No\n Esc to cancel\n"
	got := parsePrompt(pane)
	if len(got.Options) != 2 || got.Options[1].Label != "No" || got.Question != "Do it?" {
		t.Fatalf("got %+v", got)
	}
}

func TestParsePromptReadsANoticeDialogWithUnnumberedChoices(t *testing.T) {
	pane, err := os.ReadFile("testdata/prompt-autocompact.txt")
	if err != nil {
		t.Fatal(err)
	}
	got := parsePrompt(string(pane))
	want := api.SessionPrompt{
		Title:    "Autocompact now defaults to 400k tokens",
		Question: "Auto will now compact near 400k tokens instead of 1M. Quality should stay the same for most tasks at lower usage and cost, especially on long sessions. You can change your model's compaction threshold at any time with /autocompact.",
		ClosesIn: 16,
		Options: []api.SessionPromptOption{
			{Label: "Apply (all models)", Keys: []string{"Enter"}, Selected: true},
			{Label: "Apply (Opus 5.5 only)", Keys: []string{"Down", "Enter"}},
			{Label: "Keep 1M", Keys: []string{"Down", "Down", "Enter"}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
}

func TestParsePromptNavigatesUpToChoicesAboveTheHighlight(t *testing.T) {
	pane := "────────────────────────────────────────\n  Pick one\n\n    First\n  ❯ Second\n\n  Enter to confirm · Esc to close\n"
	got := parsePrompt(pane)
	if got.Question != "Pick one" || len(got.Options) != 2 || !reflect.DeepEqual(got.Options[0].Keys, []string{"Up", "Enter"}) {
		t.Fatalf("got %#v", got)
	}
}

func TestParsePromptIgnoresPlainTextAboveAFooter(t *testing.T) {
	pane := "────────────────────────────────────────\n  Some text\n  more text\n\n  Esc to close\n"
	if got := parsePrompt(pane); len(got.Options) != 0 {
		t.Fatalf("got %#v", got)
	}
}

func TestParsePromptPrefersTheDialogOverAnOlderNumberedList(t *testing.T) {
	pane := "Steps:\n1. install\n2. build\n────────────────────────────────────────\n  Notice\n\n  ❯ Apply\n    Keep\n\n  Enter to confirm · Esc to close\n"
	got := parsePrompt(pane)
	if len(got.Options) != 2 || got.Options[0].Label != "Apply" || got.Question != "Notice" {
		t.Fatalf("got %#v", got)
	}
}

func TestParsePromptReadsALiveQuestionPane(t *testing.T) {
	pane, err := os.ReadFile("testdata/prompt-question.txt")
	if err != nil {
		t.Fatal(err)
	}
	got := parsePrompt(string(pane))
	if got.Question != "What is your favourite colour?" || got.Title != "" {
		t.Fatalf("got %#v", got)
	}
	labels := []string{}
	for _, option := range got.Options {
		labels = append(labels, option.Key+":"+option.Label)
	}
	want := []string{"1:Red", "2:Green", "3:Blue", "4:Type something.", "5:Chat about this"}
	if !reflect.DeepEqual(labels, want) {
		t.Fatalf("got %v", labels)
	}
}
