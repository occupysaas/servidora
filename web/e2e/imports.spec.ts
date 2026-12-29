import { expect, test } from '@playwright/test'
import { checkPage, open } from './helpers'

test('an administrator imports a file twice', async ({ page }) => {
  const key = `${test.info().project.name}${Date.now()}`
  await open(page, '/imports')
  await checkPage(page)
  await page.getByRole('button', { name: 'Read the file' }).click()
  await expect(page.getByText('Enter a value.')).toHaveCount(2)
  await page.getByLabel('Into the table').fill('task')
  await page.getByRole('option', { name: 'Task (task)', exact: true }).click()
  const csv = `sys_id,Title,Priority\n${key}-1,${key} one,High\n${key}-2,${key} two,Enormous\n`
  await page.getByLabel('Exported file').setInputFiles({ name: 'tasks.csv', mimeType: 'text/csv', buffer: Buffer.from(csv) })
  await page.getByRole('button', { name: 'Read the file' }).click()
  await page.getByLabel('Title', { exact: true }).selectOption({ label: 'Short description (short_description)' })
  await expect(page.getByLabel('Priority', { exact: true })).toHaveValue('priority')
  await expect(page.getByLabel('sys_id: Says which record it is')).toBeChecked()
  await checkPage(page)
  await page.getByRole('button', { name: 'Check' }).click()
  await expect(page.getByText('New: 1. Changed: 0. With a problem: 1.')).toBeVisible()
  await expect(page.getByText('Row 2')).toBeVisible()
  await checkPage(page)
  await page.getByRole('button', { name: 'Import 2 rows' }).click()
  await expect(page.getByRole('heading', { name: 'Import finished' })).toBeVisible()
  await page.getByRole('button', { name: 'Import 2 rows' }).click()
  await expect(page.getByText('New: 0. Changed: 1. With a problem: 1.')).toBeVisible()
  await checkPage(page)
  const { result } = await (await page.request.get(`/api/now/table/task?sysparm_query=short_descriptionSTARTSWITH${key}`)).json()
  expect(result).toHaveLength(1)
})
