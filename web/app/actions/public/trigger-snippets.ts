export const triggerSecretName = 'BAT_TRIGGER_URL'

export function curlSnippet(url: string) {
  return `curl -fsS -X POST -H 'Content-Type: application/json' \\\n  --data '{"sha": "abc123", "ref": "refs/heads/main"}' \\\n  '${url}'`
}

const workflowLines = [
  'name: båt QA',
  'on: push',
  'jobs:',
  '  qa:',
  '    runs-on: ubuntu-latest',
  '    timeout-minutes: 130',
  '    steps:',
  "      - name: Run the båt trigger and wait for Claude's verdict",
  '        env:',
  `          ${triggerSecretName}: \${{ secrets.${triggerSecretName} }}`,
  '          EVENT: ${{ toJSON(github.event) }}',
  '        run: |',
  `          payload=$(jq -n --arg sha "$GITHUB_SHA" --arg ref "$GITHUB_REF" --arg repository "$GITHUB_REPOSITORY" --arg pusher "$GITHUB_ACTOR" --argjson event "$EVENT" '{sha: $sha, ref: $ref, repository: $repository, pusher: $pusher, compare: $event.compare}')`,
  `          fired=$(curl -fsS -X POST -H 'Content-Type: application/json' --data "$payload" "$${triggerSecretName}")`,
  "          status_url=$(echo \"$fired\" | jq -r '.statusUrl // empty')",
  '          [ -n "$status_url" ] || { echo "båt skipped this push: another run is still active"; exit 0; }',
  '          while sleep 15; do',
  '            run=$(curl -fsS "$status_url") || continue',
  '            status=$(echo "$run" | jq -r .status)',
  '            case "$status" in finished|failed) break ;; esac',
  '          done',
  '          outcome=$(echo "$run" | jq -r .outcome)',
  "          session=$(echo \"$run\" | jq -r '.sessionUrl // empty')",
  "          summary=$(echo \"$run\" | jq -r '.summary // .error // empty')",
  '          echo "Claude session: $session"',
  '          echo "$summary"',
  '          { echo "### båt: $outcome"; echo; echo "$summary"; if [ -n "$session" ]; then echo; echo "[Open the Claude session]($session)"; fi; } >> "$GITHUB_STEP_SUMMARY"',
  '          [ "$outcome" = pass ]',
]

export function githubActionSnippet() {
  return workflowLines.join('\n') + '\n'
}

export const placeholderExamples = ['{{sha}}', '{{repository}}', '{{ref}}', '{{head_commit.message}}']
