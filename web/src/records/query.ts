import type { Field, FieldType } from './api'
import { readUTC } from './fields'

// A list's filter and order are one encoded query, as in the API. The filter
// dialog only shows those in which every condition must be true.

/** One line of a filter. `test` is a key of `tests`. */
export interface Condition {
  field: string
  test: Test
  value: string
}

const me = 'javascript:gs.getUserID()'
const myGroups = 'javascript:gs.getUser().getMyGroups()'

/** The tests that people can choose, with how each is written. `fixed` ones have
 * no value to enter. Longer operators come before those that they start with. */
export const tests = {
  empty: { operator: 'ISEMPTY', fixed: '' },
  filled: { operator: 'ISNOTEMPTY', fixed: '' },
  me: { operator: '=', fixed: me },
  myGroups: { operator: 'IN', fixed: myGroups },
  starts: { operator: 'STARTSWITH' },
  contains: { operator: 'LIKE' },
  isNot: { operator: '!=' },
  atMost: { operator: '<=' },
  atLeast: { operator: '>=' },
  is: { operator: '=' },
} as const satisfies Record<string, { operator: string; fixed?: string }>
export type Test = keyof typeof tests
export const hasValue = (test: Test) => !('fixed' in tests[test])

const forType: Record<FieldType, Test[]> = {
  text: ['contains', 'is', 'isNot', 'starts', 'empty', 'filled'],
  number: ['is', 'isNot', 'atLeast', 'atMost', 'empty', 'filled'],
  date: ['is', 'atLeast', 'atMost', 'empty', 'filled'],
  date_time: ['atLeast', 'atMost', 'empty', 'filled'],
  yes_no: ['is'],
  choice: ['is', 'isNot', 'empty', 'filled'],
  reference: ['is', 'isNot', 'empty', 'filled'],
  journal: [],
}
/** The tests that make sense for a field, the usual one first. */
export function testsFor(field: Field): Test[] {
  const some = forType[field.type]
  if (field.table === 'sys_user') return ['is', 'me', ...some.slice(1)]
  if (field.table === 'sys_user_group') return ['is', 'myGroups', ...some.slice(1)]
  return some
}

export interface Sort {
  field: string
  descending: boolean
}

/** Takes the sort orders out of a query. The first one counts most. */
export function split(query: string): { filter: string; sorts: Sort[] } {
  const terms = query.split('^')
  return {
    filter: terms.filter((t) => t && !t.startsWith('ORDERBY')).join('^'),
    sorts: terms.filter((t) => t.startsWith('ORDERBY')).map((t) => {
      const descending = t.startsWith('ORDERBYDESC')
      return { field: t.slice(descending ? 11 : 7), descending }
    }),
  }
}
export const join = (filter: string, sorts: readonly Sort[] = []) =>
  [filter, ...sorts.map((s) => `ORDERBY${s.descending ? 'DESC' : ''}${s.field}`)].filter(Boolean).join('^')

/** Reads a filter, or returns undefined if the dialog can't show all of it. */
export function read(filter: string, fields: readonly Field[]): Condition[] | undefined {
  const found: Condition[] = []
  for (const term of filter ? filter.split('^') : []) {
    const name = /^[a-z0-9_]+/.exec(term)?.[0]
    const field = fields.find((f) => f.name === name)
    if (!name || !field) return
    const rest = term.slice(name.length)
    const test = testsFor(field).toSorted((a, b) => order(a) - order(b)).find((key) => {
      const t = tests[key]
      return 'fixed' in t ? rest === t.operator + t.fixed : rest.startsWith(t.operator)
    })
    if (!test) return
    const value = hasValue(test) ? rest.slice(tests[test].operator.length) : ''
    if (value.startsWith('javascript:') || (hasValue(test) && !value)) return
    if (field.type === 'date_time' && value && Number.isNaN(readUTC(value).getTime())) return
    found.push({ field: name, test, value })
  }
  return found
}
const order = (test: Test) => Object.keys(tests).indexOf(test)

/** Writes a filter. A ^ would start another condition, so values can't have
 * one. The dialog says so before it gets here. */
export const write = (conditions: readonly Condition[]) =>
  conditions.map(({ field, test, value }) => {
    const t = tests[test]
    return field + t.operator + ('fixed' in t ? t.fixed : value.replaceAll('^', ''))
  }).join('^')
