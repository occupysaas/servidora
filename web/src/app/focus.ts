import { nextTick } from 'vue'

// For a moment, the browser leaves the focus on a button in a dialog that closed.
const lost = () => {
  const at = document.activeElement
  return !at || at === document.body || !at.checkVisibility()
}

/** The heading of the page, or of the ticket in a dialog over it. */
export const pageHeading = () => [...document.querySelectorAll<HTMLElement>('main h1')].at(-1)

/** Moves the focus on when what had it is gone. */
export async function catchFocus(target: () => HTMLElement | null | undefined) {
  // By the next frame, a dialog that was closing has given its focus back.
  await new Promise(requestAnimationFrame)
  if (lost()) target()?.focus()
}

/** Focuses something on a page that is still loading, and keeps it in view until
 * the person does something. What loads later above it would push it away. */
export function focusInView(target: HTMLElement) {
  target.tabIndex = -1
  target.focus()
  const actions = ['wheel', 'touchmove', 'pointerdown', 'keydown']
  const stop = () => {
    size.disconnect()
    for (const name of actions) removeEventListener(name, stop, true)
  }
  const size = new ResizeObserver(() => {
    if (document.activeElement === target) target.scrollIntoView({ block: 'nearest' })
    else stop()
  })
  size.observe(document.body)
  for (const name of actions) addEventListener(name, stop, { capture: true, passive: true })
}

/** After a refused form: goes to its first field with an error, and opens the
 * tab that it's in. */
export async function focusError(form: string | HTMLElement | null) {
  await nextTick()
  const root = typeof form === 'string' ? document.querySelector(form) : form
  const field = root?.querySelector<HTMLElement>('[aria-invalid=true]')
  for (let panel = field?.closest('[role=tabpanel]'); panel; panel = panel.parentElement?.closest('[role=tabpanel]')) {
    if (panel.checkVisibility()) break
    document.getElementById(panel.getAttribute('aria-labelledby')!)?.click()
    await nextTick()
  }
  field?.focus()
}

/** Items in the order they were loaded, when that isn't the order of the page. */
export type ItemList = { children: ArrayLike<Element>; lastElementChild: Element | null }

/** For "Show more": goes to the first item that was added, unless the person
 * has moved on. The button may be gone, and the new items are above it. */
export async function showMore(list: () => Pick<Element, 'children' | 'lastElementChild'> | ItemList | null | undefined, load: () => Promise<unknown>) {
  const button = document.activeElement
  const before = list()?.children.length ?? 0
  await load()
  await nextTick()
  // Without new items, "Try again" may have replaced the button after the last one.
  const item = list()?.children[before] ?? (lost() ? list()?.lastElementChild : undefined)
  if (!(item instanceof HTMLElement) || (document.activeElement !== button && !lost())) return
  item.tabIndex = -1
  item.focus()
}
