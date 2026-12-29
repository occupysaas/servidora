import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Cell, Field, Form } from './api'

/** Reads a time of the API: 2026-12-31 13:45:00 or a day, in UTC, or a time with its own zone. */
export const readUTC = (text: string) => new Date(/^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d$/.test(text) ? `${text.replace(' ', 'T')}Z` : text)
/** A time of the API, which is in UTC, as the date input has it: where the person is. */
export function toLocal(utc: string) {
  const at = readUTC(utc)
  if (Number.isNaN(at.getTime())) return ''
  const two = (n: number) => String(n).padStart(2, '0')
  return `${String(at.getFullYear()).padStart(4, '0')}-${two(at.getMonth() + 1)}-${two(at.getDate())}T${two(at.getHours())}:${two(at.getMinutes())}`
}
export const toUTC = (local: string) => (Number.isNaN(Date.parse(local)) ? '' : new Date(local).toISOString().slice(0, 19).replace('T', ' '))

export const isLong = (field: Field) => field.type === 'journal' || (field.type === 'text' && (field.maxLength ?? 0) > 255)

/** The parts of a form with their fields, short ones apart from long ones. */
export const partsOf = (form: Form, fits: (field: Field) => boolean = () => true) =>
  form.sections.map(({ label, fields }) => {
    const all = fields.map((name) => form.fields.find((f) => f.name === name)).filter((f) => f !== undefined).filter(fits)
    return { label, short: all.filter((f) => !isLong(f)), long: all.filter(isLong) }
  }).filter(({ short, long }) => short.length + long.length)

/** What a list shows if nobody chose columns: the name, then the first short fields. */
export function usualColumns(form: Form) {
  const short = form.fields.filter((f) => !isLong(f)).map((f) => f.name)
  const names = [...new Set([...(form.title ? [form.title] : []), ...short])].slice(0, 6)
  return names.length ? names : ['sys_created_on'] // something has to open a record
}

export function useFields() {
  const { t, locale } = useI18n()
  const day = computed(() => new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeZone: 'UTC' }))
  const time = computed(() => new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'short' }))
  /** What every record has, whatever its table. */
  const standard = computed<Field[]>(() => [
    { name: 'sys_created_on', label: t('field.created'), type: 'date_time' },
    { name: 'sys_created_by', label: t('field.createdBy'), type: 'text' },
    { name: 'sys_updated_on', label: t('field.updated'), type: 'date_time' },
    { name: 'sys_updated_by', label: t('field.updatedBy'), type: 'text' },
  ])
  /** A value as people read it. */
  function show(field: Field, cell: Cell | undefined): string {
    if (!cell?.value) return cell?.display_value ?? ''
    switch (field.type) {
      case 'yes_no': return t(cell.value === 'true' ? 'value.yes' : 'value.no')
      case 'date': return day.value.format(new Date(`${cell.value}T00:00:00Z`))
      case 'date_time': return time.value.format(readUTC(cell.value))
      // As text, because a number of the browser would lose digits.
      case 'number': return new Intl.NumberFormat(locale.value, { minimumFractionDigits: field.decimals ?? 0, maximumFractionDigits: field.decimals ?? 0 }).format(cell.value as unknown as number)
    }
    return cell.display_value
  }
  const moment = (at: string) => time.value.format(new Date(at))
  return { standard, show, moment }
}
