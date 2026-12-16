export type CliPlatform = 'unix' | 'windows'

export const cliPlatforms: { key: CliPlatform; label: string; shell: string }[] = [
  { key: 'unix', label: 'macOS / Linux', shell: 'Terminal' },
  { key: 'windows', label: 'Windows', shell: 'PowerShell' },
]

export function cliPlatformOf(platform: string, userAgent = ''): CliPlatform {
  if (/^win|windows/i.test(platform)) return 'windows'
  if (platform) return 'unix'
  return /windows/i.test(userAgent) ? 'windows' : 'unix'
}

export function browserCliPlatform(): CliPlatform {
  if (typeof navigator === 'undefined') return 'unix'
  let hinted = (navigator as Navigator & { userAgentData?: { platform?: string } }).userAgentData?.platform
  return cliPlatformOf(hinted || navigator.platform || '', navigator.userAgent)
}

export function installCliCommand(platform: CliPlatform, origin: string) {
  return platform === 'windows' ? `irm ${origin}/install-cli.ps1 | iex` : `curl -fsSL ${origin}/install-cli.sh | sh`
}
