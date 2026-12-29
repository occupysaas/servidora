import { expect, it } from 'vitest'
import { defaultJournalField, fileDownloadURL, formatSize, validateFileChoice, type JournalField } from './journal'

it('formats file sizes cleanly', () => {
  expect(formatSize(0)).toBe('0 B')
  expect(formatSize(512)).toBe('512 B')
  expect(formatSize(1024)).toBe('1.0 KB')
  expect(formatSize(1536)).toBe('1.5 KB')
  expect(formatSize(12 * 1024)).toBe('12 KB')
  expect(formatSize(2.5 * 1024 * 1024)).toBe('2.5 MB')
  expect(formatSize(10 * 1024 * 1024)).toBe('10 MB')
})

it('validates file choices before upload', () => {
  const max = 10 * 1024 * 1024
  expect(validateFileChoice(undefined, max)).toBe('missing')
  expect(validateFileChoice({ name: 'empty.txt', size: 0 }, max)).toBe('empty')
  expect(validateFileChoice({ name: 'huge.bin', size: max + 1 }, max)).toBe('large')
  expect(validateFileChoice({ name: '../etc/passwd', size: 10 }, max)).toBe('name')
  expect(validateFileChoice({ name: 'a\\b.txt', size: 10 }, max)).toBe('name')
  expect(validateFileChoice({ name: 'a..b.txt', size: 10 }, max)).toBe('name')
  expect(validateFileChoice({ name: '   ', size: 10 }, max)).toBe('name')
  expect(validateFileChoice({ name: 'screenshot.png', size: 2048 }, max)).toBe('')
})

it('defaults staff composers to internal work notes and requesters to comments', () => {
  const both: JournalField[] = [
    { name: 'comments', label: 'Comments', internal: false, write: true },
    { name: 'work_notes', label: 'Work notes', internal: true, write: true },
  ]
  const requesterOnly: JournalField[] = [
    { name: 'comments', label: 'Comments', internal: false, write: true },
  ]
  const readOnly: JournalField[] = [
    { name: 'comments', label: 'Comments', internal: false, write: false },
  ]
  expect(defaultJournalField(both)).toBe('work_notes')
  expect(defaultJournalField(requesterOnly)).toBe('comments')
  expect(defaultJournalField(readOnly)).toBe('')
})

it('encodes file download paths safely', () => {
  expect(fileDownloadURL('incident', '01900000000070008000000000000001', '01900000000070008000000000000002')).toBe(
    '/api/servidora/1/records/incident/01900000000070008000000000000001/files/01900000000070008000000000000002',
  )
})
