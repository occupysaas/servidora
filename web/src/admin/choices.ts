export interface Choice { value: string; label: string; active: boolean }
/** A choice while someone edits it. The value of an `old` one stays, because
 * records can have it. A new one gets its value from its label until someone
 * types another. */
export interface Line extends Choice { key: number; old: boolean; valued: boolean }

let next = 0
export const newLine = (): Line => ({ key: next++, value: '', label: '', active: true, old: false, valued: false })
export const linesOf = (choices: readonly Choice[] = [], old: boolean): Line[] => choices.map((c) => ({ ...c, key: next++, old, valued: true }))
/** Leaves out lines that nobody filled in. */
export const choicesOf = (lines: readonly Line[]): Choice[] =>
  lines.filter((c) => c.old || c.label.trim() || c.value.trim()).map(({ value, label, active }) => ({ value, label, active }))
