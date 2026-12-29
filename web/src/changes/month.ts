/** The days that a calendar shows for a month such as 2027-01: whole weeks, from
 * the first day of the week in `locale`. Days are midnights where the person is. */
export function daysOf(month: string, locale: string) {
  const [year, number] = month.split('-').map(Number) as [number, number]
  const first = new Date(year, number - 1, 1)
  const begins = firstDay(locale)
  const before = (first.getDay() - begins + 7) % 7
  const last = new Date(year, number, 0).getDate()
  // Through the parts of the date, because not every day has 24 hours.
  return Array.from({ length: Math.ceil((before + last) / 7) * 7 }, (_, i) => new Date(year, number - 1, 1 - before + i))
}

/** 0 is Sunday, as in getDay. */
function firstDay(locale: string) {
  const at = new Intl.Locale(locale) as Intl.Locale & { getWeekInfo?: () => { firstDay: number }; weekInfo?: { firstDay: number } }
  return ((at.getWeekInfo?.() ?? at.weekInfo)?.firstDay ?? 1) % 7
}

export const nameOf = (day: Date) => `${String(day.getFullYear()).padStart(4, '0')}-${String(day.getMonth() + 1).padStart(2, '0')}`
export const isMonth = (text: string) => /^\d{4}-(0[1-9]|1[0-2])$/.test(text) && Number(text.slice(0, 4)) >= 1000
export function monthAfter(month: string, step: number) {
  const [year, number] = month.split('-').map(Number) as [number, number]
  return nameOf(new Date(year, number - 1 + step, 1))
}

/** What takes place on a day, even if it began before. */
export function on<T extends { start: Date; end: Date }>(all: readonly T[], day: Date) {
  const after = new Date(day.getFullYear(), day.getMonth(), day.getDate() + 1)
  return all.filter((x) => x.start < after && x.end > day)
}
