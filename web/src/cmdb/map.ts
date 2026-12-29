import { call } from '../api/client'

export interface Item { sys_id: string; sys_class_name: string; label: string; name: string; level: number }
export interface Relation { sys_id: string; parent: string; child: string; type: string }
export interface ItemMap { nodes: Item[]; edges: Relation[]; more: boolean }
export const getMap = (id: string, depth: number) => call<ItemMap>('GET', `/cmdb/graph/${id}?depth=${depth}`)

export const box = { width: 208, height: 60, across: 72, down: 20 }

/** Where every item stands: a column for each level, what depends on the item
 * first. Items stand near those that they are connected with. */
export function arrange(map: ItemMap) {
  const levels = [...new Set(map.nodes.map((n) => n.level))].sort((a, b) => a - b)
  const places = new Map<string, { x: number; y: number; column: number }>()
  const columns = levels.map((level) => map.nodes.filter((n) => n.level === level))
  const tallest = Math.max(1, ...columns.map((c) => c.length))
  const step = box.height + box.down
  const near = new Map<string, string[]>(map.nodes.map((n) => [n.sys_id, []]))
  for (const e of map.edges) {
    near.get(e.parent)?.push(e.child)
    near.get(e.child)?.push(e.parent)
  }
  // From the middle outwards, so that every column can follow the one before.
  const middle = levels.indexOf(0)
  const order = levels.map((_, i) => i).sort((a, b) => Math.abs(a - middle) - Math.abs(b - middle))
  for (const column of order) {
    const height = (n: Item) => {
      const ys = near.get(n.sys_id)!.flatMap((id) => places.get(id)?.y ?? [])
      return ys.length ? ys.reduce((a, b) => a + b, 0) / ys.length : Infinity
    }
    const sorted = columns[column]!.map((n) => ({ n, y: height(n) })).sort((a, b) => (a.y === b.y ? 0 : a.y - b.y))
    const top = ((tallest - sorted.length) * step) / 2
    sorted.forEach(({ n }, i) => places.set(n.sys_id, { x: column * (box.width + box.across), y: top + i * step, column }))
  }
  return { places, width: levels.length * (box.width + box.across) - box.across, height: tallest * step - box.down }
}

/** What a kind of relationship says, read from the parent and from the child. */
export function words(type: string): [string, string] {
  const [down = '', up = ''] = type.split('::')
  return [down, up || down]
}
