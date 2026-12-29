/** Formats a duration in seconds as a compact human-readable span (e.g. "2h 30m"). */
export function formatDuration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds))
  if (s === 0) return '0m'
  const days = Math.floor(s / 86400)
  const hours = Math.floor((s % 86400) / 3600)
  const minutes = Math.floor((s % 3600) / 60)
  const remSec = s % 60
  const parts: string[] = []
  if (days > 0) parts.push(`${days}d`)
  if (hours > 0) parts.push(`${hours}h`)
  if (minutes > 0) parts.push(`${minutes}m`)
  if (days === 0 && hours === 0 && remSec > 0) parts.push(`${remSec}s`)
  return parts.join(' ')
}

export const units = { seconds: 1, minutes: 60, hours: 3600, days: 86400 } as const
export type Unit = keyof typeof units

/** Splits a duration into a whole number of the largest unit that keeps it exact. */
export function splitDuration(seconds: number): { amount: number; unit: Unit } {
  const unit = (['days', 'hours', 'minutes'] as const).find((u) => seconds > 0 && seconds % units[u] === 0) ?? 'seconds'
  return { amount: seconds / units[unit], unit }
}

/** Formats a minute-of-day (0..1440) as HH:MM. */
export function formatMinute(minute: number): string {
  const clamped = Math.max(0, Math.min(1440, Math.round(minute)))
  const h = Math.floor(clamped / 60)
  const m = clamped % 60
  return `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}`
}

/** Parses HH:MM (00:00..24:00) into minute-of-day, or returns undefined if invalid. */
export function parseMinute(text: string): number | undefined {
  const m = /^(\d{1,2}):(\d{2})$/.exec(text.trim())
  if (!m) return undefined
  const h = Number(m[1])
  const min = Number(m[2])
  if (min > 59) return undefined
  if (h === 24 && min === 0) return 1440
  if (h > 23) return undefined
  return h * 60 + min
}

/** Clamps a progress percentage to [0, 100] for visual progress bars. */
export function clampPercent(pct: number): number {
  if (!Number.isFinite(pct) || pct <= 0) return 0
  if (pct >= 100) return 100
  return Math.round(pct)
}
