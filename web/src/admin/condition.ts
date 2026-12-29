import { useI18n } from 'vue-i18n'
import type { Field } from '../records/api'
import { useFields } from '../records/fields'
import { hasValue, read } from '../records/query'

/** Says in words what a condition asks for, or shows it as it is stored. */
export function useCondition(fields: () => readonly Field[]) {
  const { t } = useI18n()
  const { show } = useFields()
  function describe(condition: string) {
    const lines = read(condition, fields())
    if (!lines) return condition
    return lines.map(({ field: name, test, value }) => {
      const field = fields().find((f) => f.name === name)!
      const label = field.choices?.find((c) => c.value === value)?.label ?? value
      return [field.label, t(`test.${test}`), hasValue(test) ? show(field, { value, display_value: label }) : ''].filter(Boolean).join(' ')
    }).join(', ')
  }
  return { describe }
}
