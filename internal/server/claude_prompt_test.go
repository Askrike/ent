package server

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/tuipane"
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

const describedQuestionPane = `  Ask · Option
  Which of these four long options do you prefer?
  ❯ 1. A quiet weekend cabin in the mountains with a wood stove fire
       Snowy pines, a crackling stove, no internet, and a stack of unread books.
    2. A sunny beach town with fresh seafood and long evening walks
       Warm sand, grilled fish at a harbor café, and sunsets over the water.
    3. Type something else
  ↑/↓ to navigate · enter to select · esc to cancel
`

func TestParsePromptJoinsALongQuestionClaudeCodeQuotesWithABar(t *testing.T) {
	rule := strings.Repeat("─", 60)
	pane := rule + `

  Ask · Language

  │ We are starting a new command-line tool that needs to be
  │ easy for the team to maintain, so which language fits?

  ❯ 1. Go
    2. Rust
    3. Type something else
  ↑/↓ to navigate · enter to select · esc to cancel
`
	got := parsePrompt(pane)
	if got.Title != "Ask · Language" || got.Question != "We are starting a new command-line tool that needs to be easy for the team to maintain, so which language fits?" {
		t.Fatalf("got title %q question %q", got.Title, got.Question)
	}
}

func TestParsePromptReadsOptionDescriptions(t *testing.T) {
	got := parsePrompt(describedQuestionPane)
	details := []string{}
	for _, option := range got.Options {
		details = append(details, option.Key+":"+option.Detail)
	}
	want := []string{"1:Snowy pines, a crackling stove, no internet, and a stack of unread books.", "2:Warm sand, grilled fish at a harbor café, and sunsets over the water.", "3:"}
	if !reflect.DeepEqual(details, want) {
		t.Fatalf("got %q", details)
	}
	for _, option := range parsePrompt(questionPane).Options {
		if option.Detail != "" {
			t.Fatalf("a description that repeats its label is shown: %+v", option)
		}
	}
}

func TestColourPromptTellsWrappedLabelsFromDescriptions(t *testing.T) {
	screen, err := os.ReadFile("testdata/question-narrow.ansi")
	if err != nil {
		t.Fatal(err)
	}
	got := parseColourPrompt(string(screen))
	want := [][2]string{
		{"Learn to bake sourdough bread from scratch over a long weekend", "A hands-on project that rewards patience with fresh loaves you made yourself."},
		{"Build a small vegetable garden on a sunny balcony or backyard", "An outdoor hobby that grows over the season and ends with your own harvest."},
		{"Start a weekly board game night with friends and neighbors", "A social routine that brings people together around strategy, luck and snacks."},
		{"Type something else", ""},
	}
	if len(got.Options) != len(want) {
		t.Fatalf("options %+v", got.Options)
	}
	for index, option := range got.Options {
		if option.Label != want[index][0] || option.Detail != want[index][1] {
			t.Errorf("option %d: %q / %q", index+1, option.Label, option.Detail)
		}
	}
}

func TestColourPromptKeepsWrappedPermissionOptionsWhole(t *testing.T) {
	screen, err := os.ReadFile("testdata/permission-narrow.ansi")
	if err != nil {
		t.Fatal(err)
	}
	labels := []string{}
	for _, option := range parseColourPrompt(string(screen)).Options {
		labels = append(labels, option.Label+"|"+option.Detail)
	}
	want := []string{
		"Yes|",
		"Yes, and don't ask again for mkdir -p /home/user/permdir/nested/deeper and touch /home/user/permdir/nested/deeper/a.txt commands in /home/user|",
		"Yes, and switch to auto mode · auto mode handles these prompts for you|",
		"No|",
	}
	if !reflect.DeepEqual(labels, want) {
		t.Fatalf("got %q", labels)
	}
}

func TestParsePromptReadsADialogUnderAnUpperBlockBorder(t *testing.T) {
	pane, err := os.ReadFile("testdata/prompt-switch-model-after-turn.txt")
	if err != nil {
		t.Fatal(err)
	}
	got := parsePrompt(string(pane))
	if got.Title != "Switch model?\nYour next response will be slower and use more tokens" || !strings.HasPrefix(got.Question, "This conversation is cached") || len(got.Options) != 2 {
		t.Fatalf("got %+v", got)
	}
}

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

func readPane(t *testing.T, name string) api.SessionPrompt {
	t.Helper()
	pane, err := os.ReadFile("testdata/prompt-" + name + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	return parsePrompt(string(pane))
}

func TestParsePromptReadsTheRewindPickerWithItsTwoLineEntries(t *testing.T) {
	got := readPane(t, "rewind-list")
	want := []api.SessionPromptOption{
		{Label: "Reply with exactly: ALPHA", Detail: "No code changes", Keys: []string{"Up", "Enter"}},
		{Label: "(current)", Keys: []string{"Enter"}, Selected: true},
	}
	if got.Title != "Rewind" || !reflect.DeepEqual(got.Options, want) {
		t.Fatalf("got %#v", got)
	}
	if got.Screen != nil || got.Input {
		t.Fatalf("a parsed menu needs no raw screen: %#v", got)
	}
}

func TestParsePromptReadsLongerRewindPickers(t *testing.T) {
	pane := "────────────────────────────────────────\n  Rewind\n\n  Restore the code and/or conversation to the point before…\n\n    Create a.txt\n    Code changes unknown\n\n    Append two\n    a.txt +1\n\n  ❯ (current)\n\n  ↑/↓ to navigate · Enter to continue · Esc to cancel\n"
	got := parsePrompt(pane)
	want := []api.SessionPromptOption{
		{Label: "Create a.txt", Detail: "Code changes unknown", Keys: []string{"Up", "Up", "Enter"}},
		{Label: "Append two", Detail: "a.txt +1", Keys: []string{"Up", "Enter"}},
		{Label: "(current)", Keys: []string{"Enter"}, Selected: true},
	}
	if !reflect.DeepEqual(got.Options, want) || got.Question != "Restore the code and/or conversation to the point before…" {
		t.Fatalf("got %#v", got)
	}
}

func TestParsePromptReadsTheRewindConfirmationThatHasNoFooter(t *testing.T) {
	got := readPane(t, "rewind-confirm")
	labels := []string{}
	for _, option := range got.Options {
		labels = append(labels, option.Key+":"+option.Label)
	}
	want := []string{"1:Restore conversation", "2:Summarize from here", "3:Summarize up to here", "4:Never mind"}
	if !reflect.DeepEqual(labels, want) || !got.Options[0].Selected {
		t.Fatalf("got %#v", got)
	}
	if got.Title != "Rewind" {
		t.Fatalf("title %q", got.Title)
	}
}

func TestParsePromptOffersTheMCPServerActions(t *testing.T) {
	got := readPane(t, "mcp-server")
	if len(got.Options) != 3 || got.Options[0].Label != "Authenticate" || !reflect.DeepEqual(got.Options[2].Keys, []string{"Down", "Down", "Enter"}) {
		t.Fatalf("got %#v", got)
	}
}

func TestParsePromptShowsTheRawScreenOfADialogItCannotRead(t *testing.T) {
	got := readPane(t, "mcp-list")
	if len(got.Options) != 0 {
		t.Fatalf("the server list has headers between its entries and must not become buttons: %#v", got.Options)
	}
	screen := strings.Join(got.Screen, "\n")
	for _, want := range []string{"MCP servers", "❯ ✔ ent", "⚠ linear", "Esc to close"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("screen lacks %q:\n%s", want, screen)
		}
	}
	if strings.Contains(screen, "Claude Code v") || strings.Contains(screen, "\n\n\n") {
		t.Fatalf("screen should hold only the dialog, with blank runs collapsed:\n%s", screen)
	}
}

func TestParsePromptReadsTheMCPSignInWithItsWrappedLink(t *testing.T) {
	got := readPane(t, "mcp-auth")
	if !got.Input || len(got.Options) != 0 {
		t.Fatalf("got %#v", got)
	}
	if len(got.Links) != 1 {
		t.Fatalf("links %#v", got.Links)
	}
	link := got.Links[0]
	for _, want := range []string{"https://mcp.linear.app/authorize?response_type=code", "redirect_uri=http%3A%2F%2Flocalhost%3A54419%2Fcallback", "scope=read+write", "resource=https%3A%2F%2Fmcp.linear.app%2Fmcp"} {
		if !strings.Contains(link, want) {
			t.Fatalf("link lacks %q: %s", want, link)
		}
	}
	if strings.Contains(link, " ") {
		t.Fatalf("link has a space: %s", link)
	}
	if got.Title != "Authenticate with linear" || !strings.Contains(got.Question, "paste the URL from your browser") {
		t.Fatalf("title %q question %q", got.Title, got.Question)
	}
	for _, paragraph := range append(got.Body, got.Question) {
		if strings.Contains(paragraph, "mcp.linear.app/authorize") {
			t.Fatalf("the link should not be repeated in the text: %q", paragraph)
		}
	}
}

func TestARejectedSignInAddressKeepsTheSignInSteps(t *testing.T) {
	got := readPane(t, "mcp-auth-rejected")
	if !got.Input || len(got.Links) != 1 || got.Title != "Authenticate with linear" {
		t.Fatalf("got %#v", got)
	}
	if !strings.HasPrefix(got.Problem, "That isn't this sign-in's redirect URL") {
		t.Fatalf("problem %q", got.Problem)
	}
	if clean := readPane(t, "mcp-auth"); clean.Problem != "" {
		t.Fatalf("no problem expected, got %q", clean.Problem)
	}
}

func TestTextBelowAnInputFieldThatIsNotAnErrorIsNotAField(t *testing.T) {
	got := parsePrompt("  Name\n  >\n  some other text\n\n  Enter to submit · Esc to go back\n")
	if got.Input {
		t.Fatalf("got %#v", got)
	}
}

func TestParsePromptReadsWhatIsTypedInClaudesInputBox(t *testing.T) {
	if got := readPane(t, "draft"); got.Draft != "a draft line" || len(got.Options) != 0 || got.Screen != nil {
		t.Fatalf("got %#v", got)
	}
	if got := readPane(t, "idle"); got.Draft != "" {
		t.Fatalf("an empty box has no draft: %#v", got)
	}
	pane := "────────────────────────────────────────\n❯ first line\n  second line\n────────────────────────────────────────\n  ⏵⏵ auto mode on\n"
	if got := parsePrompt(pane); got.Draft != "first line\nsecond line" {
		t.Fatalf("got %q", got.Draft)
	}
}

func TestParsePromptIgnoresFooterWordsFarFromTheBottom(t *testing.T) {
	pane := "● Press Enter to continue when ready.\n" + strings.Repeat("output\n", 6) + "────────────────────────────────────────\n❯ \n────────────────────────────────────────\n  ⏵⏵ auto mode on\n"
	if got := parsePrompt(pane); len(got.Options) != 0 || got.Screen != nil || got.Input {
		t.Fatalf("got %#v", got)
	}
}

func TestPromptFooterReadsElicitationsAndLowercaseHints(t *testing.T) {
	elicitation := "  MCP server \u201cent\u201d requests your input\n  Claude wants this sandbox's Chrome signed in to httpbin.org.\n\n    How*:  Copy my sign-in from Chrome on this computer\n\n  \u276f Accept    Decline\n\n  Esc to cancel \u00b7 \u2191/\u2193 to navigate\n"
	if lastFooter(strings.Split(elicitation, "\n")) < 0 {
		t.Fatal("missed the elicitation footer")
	}
	if lastFooter([]string{"  pick one", "  esc to cancel"}) < 0 {
		t.Fatal("missed a lowercase esc to cancel")
	}
	if lastFooter([]string{"\u273b Working\u2026 (12s \u00b7 esc to interrupt)"}) >= 0 {
		t.Fatal("took the working line for a prompt")
	}
}

func TestPromptStillShownComparesTheWholeQuestion(t *testing.T) {
	prompt := parsePrompt(questionPane)
	expect := api.PromptOnScreen{Title: prompt.Title, Question: prompt.Question}
	for _, option := range prompt.Options {
		expect.Options = append(expect.Options, option.Label)
	}
	if !promptStillShown(prompt, expect) {
		t.Fatal("the question on screen was not recognised")
	}
	expect.Options[1] = "Yes, and don't ask again"
	if promptStillShown(prompt, expect) || promptStillShown(parsePrompt(""), api.PromptOnScreen{Question: prompt.Question}) {
		t.Fatal("keys meant for another question would be sent")
	}
}

func TestModelSwitchWaitsForAnOpenDialog(t *testing.T) {
	if !waitsForAnswer(parsePrompt(questionPane)) || !waitsForAnswer(parsePrompt(permissionPane)) {
		t.Fatal("a model switch would be typed into an open dialog")
	}
	idle := "────────────────────\n❯ half typed\n────────────────────\n  ⏵⏵ auto mode on (shift+tab to cycle)\n"
	if waitsForAnswer(parsePrompt(idle)) {
		t.Fatal("the input box was taken for a dialog")
	}
}

func TestAnOpenMenuHidesTheInputBox(t *testing.T) {
	screen, err := os.ReadFile("testdata/config-menu.ansi")
	if err != nil {
		t.Fatal(err)
	}
	if _, shown := tuipane.InputDraft(string(screen)); shown {
		t.Fatal("the /config menu was read as Claude's input box, so a model switch would be typed into its search")
	}
}

func TestPlanApprovalShowsThePlanAndItsOptions(t *testing.T) {
	screen, err := os.ReadFile("testdata/plan-approval.ansi")
	if err != nil {
		t.Fatal(err)
	}
	prompt := colourScreenPrompt(string(screen))
	if prompt.Question != "Would you like to proceed?" || !strings.HasPrefix(prompt.Title, "Ready to code?") || len(prompt.Body) != 1 || !strings.Contains(prompt.Body[0], "1. Write hello to /home/user/plan-test.txt") {
		t.Fatalf("the plan is missing from the card: %+v", prompt)
	}
	if len(prompt.Options) != 3 || prompt.Options[2].Label != "Tell Claude what to change" || prompt.Options[2].Detail != "" {
		t.Fatalf("options %+v", prompt.Options)
	}
}

func TestQuestionTabsReadAsOneHeading(t *testing.T) {
	pane := "────────────────────────────────────────\n  Ask  Color ✔   Pet   Submit\n\n  Cat or dog?\n\n  ❯ 1. Cat\n    2. Dog\n    3. Type something else\n\n  ↑/↓ to navigate · ←/→ to switch · enter to select · esc to cancel\n"
	if got := parsePrompt(pane).Title; got != "Ask · Color ✔ · Pet · Submit" {
		t.Fatalf("title %q", got)
	}
}

func TestPlanApprovalDropsTerminalKeyHintsFromItsOptions(t *testing.T) {
	pane := "────────────────────────────────────────\n Would you like to proceed?\n\n ❯ 1. Yes, and use auto mode\n   2. Yes, manually approve edits\n   3. Tell Claude what to change\n      shift+tab to approve with this feedback\n ↑ 1 more line\n ctrl+g to edit in Vim · ~/.claude/plans/a.md · esc to cancel\n"
	prompt := parsePrompt(pane)
	if prompt.Question != "Would you like to proceed?" || len(prompt.Options) != 3 {
		t.Fatalf("prompt %+v", prompt)
	}
	for _, option := range prompt.Options {
		if option.Detail != "" {
			t.Fatalf("a terminal key hint reached the card: %+v", option)
		}
	}
}

func TestPlanApprovalNamesThePlanFileOnItsFooter(t *testing.T) {
	screen, err := os.ReadFile("testdata/plan-approval.ansi")
	if err != nil {
		t.Fatal(err)
	}
	if got := planFileOnScreen(string(screen), colourScreenPrompt(string(screen))); got != "plan-how-to-create-glimmering-rabbit" {
		t.Fatalf("plan file %q", got)
	}
	if got := planFileScript("quiet-fox"); got != `cat "$HOME/.claude/plans/quiet-fox.md"` {
		t.Fatalf("script %q", got)
	}
	unsafe := "Plan\n ❯ 1. Yes\n   2. No\n ctrl+g to edit in Vim · .claude/plans/x;rm -rf ~.md · esc to cancel\n"
	if got := planFileOnScreen(unsafe, parsePrompt(unsafe)); got != "" {
		t.Fatalf("read a plan file from an unsafe name %q", got)
	}
	idle := "some output mentioning .claude/plans/quiet-fox.md\n> \n"
	if got := planFileOnScreen(idle, api.SessionPrompt{}); got != "" {
		t.Fatalf("read a plan file with no prompt open: %q", got)
	}
}
