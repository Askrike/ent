package server

import (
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
		Question: "Do you want to proceed?",
		Options: []api.SessionPromptOption{
			{Key: "1", Label: "Yes", Selected: true},
			{Key: "2", Label: "Yes, and always allow access to /home/user/permdir from this project"},
			{Key: "3", Label: "Yes, and switch to auto mode · auto mode handles these prompts for you"},
			{Key: "4", Label: "No"},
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
