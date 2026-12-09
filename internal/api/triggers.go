package api

import "time"

const (
	TriggerSourceWebhook = "webhook"

	TriggerTargetFork     = "fork"
	TriggerTargetSandbox  = "sandbox"
	TriggerTargetTemplate = "template"

	TriggerCleanupStop   = "stop"
	TriggerCleanupDelete = "delete"
	TriggerCleanupKeep   = "keep"

	TriggerConcurrencySkip     = "skip"
	TriggerConcurrencyParallel = "parallel"
)

type TriggerRunStatus string

const (
	TriggerRunQueued   TriggerRunStatus = "queued"
	TriggerRunStarting TriggerRunStatus = "starting"
	TriggerRunRunning  TriggerRunStatus = "running"
	TriggerRunFinished TriggerRunStatus = "finished"
	TriggerRunFailed   TriggerRunStatus = "failed"
	TriggerRunSkipped  TriggerRunStatus = "skipped"
)

func (s TriggerRunStatus) Done() bool {
	return s == TriggerRunFinished || s == TriggerRunFailed || s == TriggerRunSkipped
}

type TriggerOutcome string

const (
	TriggerOutcomePass    TriggerOutcome = "pass"
	TriggerOutcomeFail    TriggerOutcome = "fail"
	TriggerOutcomeUnknown TriggerOutcome = "unknown"
)

type Trigger struct {
	ID             string      `json:"id"`
	Name           string      `json:"name"`
	Source         string      `json:"source"`
	Target         string      `json:"target"`
	SandboxID      string      `json:"sandboxId"`
	SandboxName    string      `json:"sandboxName"`
	TemplateID     string      `json:"templateId,omitempty"`
	TemplateName   string      `json:"templateName,omitempty"`
	Prompt         string      `json:"prompt"`
	Cwd            string      `json:"cwd,omitempty"`
	Model          string      `json:"model,omitempty"`
	Cleanup        string      `json:"cleanup"`
	Concurrency    string      `json:"concurrency"`
	MaxRunsPerDay  int         `json:"maxRunsPerDay"`
	Enabled        bool        `json:"enabled"`
	UserID         string      `json:"userId"`
	Owner          string      `json:"owner,omitempty"`
	CreatedAt      time.Time   `json:"createdAt"`
	LastRunAt      *time.Time  `json:"lastRunAt,omitempty"`
	LastRun        *TriggerRun `json:"lastRun,omitempty"`
	URL            string      `json:"url,omitempty"`
	GitHubWorkflow string      `json:"githubWorkflow,omitempty"`
}

type CreateTriggerRequest struct {
	Name          string `json:"name"`
	Target        string `json:"target"`
	Sandbox       string `json:"sandbox"`
	Template      string `json:"template,omitempty"`
	Prompt        string `json:"prompt"`
	Cwd           string `json:"cwd,omitempty"`
	Model         string `json:"model,omitempty"`
	Cleanup       string `json:"cleanup,omitempty"`
	Concurrency   string `json:"concurrency,omitempty"`
	MaxRunsPerDay int    `json:"maxRunsPerDay,omitempty"`
}

type UpdateTriggerRequest struct {
	Name          *string `json:"name,omitempty"`
	Prompt        *string `json:"prompt,omitempty"`
	Cwd           *string `json:"cwd,omitempty"`
	Model         *string `json:"model,omitempty"`
	Cleanup       *string `json:"cleanup,omitempty"`
	Concurrency   *string `json:"concurrency,omitempty"`
	MaxRunsPerDay *int    `json:"maxRunsPerDay,omitempty"`
	Enabled       *bool   `json:"enabled,omitempty"`
}

type TriggerRun struct {
	ID              string           `json:"id"`
	TriggerID       string           `json:"triggerId"`
	TriggerName     string           `json:"triggerName,omitempty"`
	SandboxID       string           `json:"sandboxId,omitempty"`
	SandboxName     string           `json:"sandboxName,omitempty"`
	TemplateVersion int              `json:"templateVersion,omitempty"`
	SessionID       string           `json:"sessionId,omitempty"`
	SessionURL      string           `json:"sessionUrl,omitempty"`
	Status          TriggerRunStatus `json:"status"`
	Outcome         TriggerOutcome   `json:"outcome"`
	Summary         string           `json:"summary,omitempty"`
	Error           string           `json:"error,omitempty"`
	Event           string           `json:"event,omitempty"`
	CreatedAt       time.Time        `json:"createdAt"`
	FinishedAt      *time.Time       `json:"finishedAt,omitempty"`
}

type TriggerFired struct {
	Run       string `json:"run,omitempty"`
	StatusURL string `json:"statusUrl,omitempty"`
	Skipped   bool   `json:"skipped,omitempty"`
}

type TriggerReport struct {
	Run     string         `json:"run,omitempty"`
	Outcome TriggerOutcome `json:"outcome"`
	Summary string         `json:"summary"`
}

const TriggerMaxRunsPerDayLimit = 100

const TriggerSecretName = "BAT_TRIGGER_URL"

const GitHubWorkflow = `name: båt QA
on:
  push:
    branches: ['**']
  workflow_dispatch:
concurrency:
  group: bat-qa
  cancel-in-progress: false
jobs:
  qa:
    runs-on: ubuntu-latest
    timeout-minutes: 130
    steps:
      - name: Run the båt trigger and wait for Claude's verdict
        env:
          BAT_TRIGGER_URL: ${{ secrets.BAT_TRIGGER_URL }}
        run: |
          [ -n "$BAT_TRIGGER_URL" ] || { echo "::error::Store the trigger's webhook URL as the repository secret BAT_TRIGGER_URL"; exit 1; }
          payload=$(jq -c --arg sha "$GITHUB_SHA" --arg ref "$GITHUB_REF" --arg repository "$GITHUB_REPOSITORY" --arg pusher "$GITHUB_ACTOR" '{sha: $sha, ref: $ref, repository: $repository, pusher: $pusher, compare: .compare, head_commit: (.head_commit | if . then {message, url, author: .author.name} else null end)}' "$GITHUB_EVENT_PATH")
          fired=$(curl -fsS -X POST -H 'Content-Type: application/json' --data "$payload" "$BAT_TRIGGER_URL")
          status_url=$(echo "$fired" | jq -r '.statusUrl // empty')
          if [ -z "$status_url" ]; then
            echo "::warning::båt did not test this commit because another run of the trigger was still active"
            echo "### båt: not tested, another run was still active" >> "$GITHUB_STEP_SUMMARY"
            exit 0
          fi
          misses=0
          while sleep 15; do
            if ! run=$(curl -fsS "$status_url"); then
              misses=$((misses + 1))
              [ "$misses" -lt 20 ] || { echo "::error::båt has not answered about this run for 5 minutes"; exit 1; }
              continue
            fi
            misses=0
            status=$(echo "$run" | jq -r .status)
            case "$status" in finished|failed) break ;; esac
          done
          outcome=$(echo "$run" | jq -r .outcome)
          session=$(echo "$run" | jq -r '.sessionUrl // empty')
          summary=$(echo "$run" | jq -r '.summary // .error // empty')
          echo "Claude session: $session"
          echo "$summary"
          { echo "### båt: $outcome"; echo; echo "$summary"; if [ -n "$session" ]; then echo; echo "[Open the Claude session]($session)"; fi; } >> "$GITHUB_STEP_SUMMARY"
          [ "$status" = finished ] && [ "$outcome" = pass ]
`
