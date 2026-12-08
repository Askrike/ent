export const triggerSecretName = 'BAT_TRIGGER_URL'

export function curlSnippet(url: string) {
  return `curl -fsS -X POST -H 'Content-Type: application/json' \\\n  --data '{"sha": "abc123", "ref": "refs/heads/main"}' \\\n  '${url}'`
}

export const workflowPath = '.github/workflows/bat-qa.yml'

export const secretCommand = `gh secret set ${triggerSecretName}`

export const placeholderExamples = ['{{sha}}', '{{repository}}', '{{ref}}', '{{head_commit.message}}']
