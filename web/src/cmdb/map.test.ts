import { expect, test } from 'vitest'
import { arrange, box, words, type ItemMap } from './map'

const item = (sys_id: string, level: number) => ({ sys_id, level, sys_class_name: 'cmdb_ci', label: 'Item', name: sys_id })
const relation = (parent: string, child: string) => ({ sys_id: parent + child, parent, child, type: '' })

test('every level has a column, and nothing overlaps', () => {
  const map: ItemMap = { more: false, nodes: [item('a', 0), item('up', -1), item('x', 1), item('y', 1), item('deep', 2)], edges: [relation('up', 'a'), relation('a', 'x'), relation('a', 'y'), relation('y', 'deep')] }
  const { places, width, height } = arrange(map)
  expect([...places.values()].map((p) => p.column).sort()).toEqual([0, 1, 2, 2, 3])
  expect(places.get('up')!.x).toBeLessThan(places.get('a')!.x)
  expect(Math.abs(places.get('x')!.y - places.get('y')!.y)).toBeGreaterThanOrEqual(box.height)
  expect(width).toBe(4 * box.width + 3 * box.across)
  expect(height).toBe(2 * box.height + box.down)
})
test('items stand in the order of what they are connected with', () => {
  const map: ItemMap = { more: false, nodes: [item('a', 0), item('x', 1), item('y', 1), item('1', 2), item('2', 2)], edges: [relation('a', 'x'), relation('a', 'y'), relation('y', '1'), relation('x', '2')] }
  const { places } = arrange(map)
  expect(places.get('2')!.y).toBeLessThan(places.get('1')!.y)
})
test('kinds have a word for each side', () => {
  expect(words('Depends on::Used by')).toEqual(['Depends on', 'Used by'])
  expect(words('Next to')).toEqual(['Next to', 'Next to'])
})
