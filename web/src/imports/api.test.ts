import { expect, test } from 'vitest'
import { decode } from './api'

test('reads files in UTF-8 and in the old Western encoding', () => {
  expect(decode(new TextEncoder().encode('Gerät €').buffer as ArrayBuffer)).toBe('Gerät €')
  expect(decode(new Uint8Array([0x47, 0x65, 0x72, 0xe4, 0x74, 0x20, 0x80]).buffer)).toBe('Gerät €')
})
