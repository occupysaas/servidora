import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'

const dialog = (page: Page) => page.locator('dialog[open]').last()
const button = (page: Page, name: string) => dialog(page).getByRole('button', { name, exact: true })

test('an administrator decides who gets a task', async ({ page }) => {
  const key = `${test.info().project.name}${Date.now()}`
  await open(page, '/')
  const headers = { Origin: new URL(page.url()).origin }
  const post = async (path: string, data: object) => {
    const reply = await page.request.post(path, { data, headers })
    expect(reply.status()).toBe(201)
    return reply.json()
  }
  // A table of its own, so that other tests keep their tasks.
  const table = `x_${key}`
  await post('/api/servidora/1/tables', { name: table, label: `Jobs ${key}`, extends: 'task', fields: [] })
  await post('/api/now/table/sys_user_group', { name: `Printers ${key}` })

  await open(page, `/tables?open=${table}&tab=assignment`)
  await expect(dialog(page).getByText('No rules yet')).toBeVisible()
  await checkPage(page)
  await button(page, 'Add a rule').click()
  await button(page, 'Save').click()
  await expect(dialog(page).getByText('Choose a group, a person or both.')).toBeVisible()
  await dialog(page).getByLabel('Name', { exact: true }).fill('Printers')
  await dialog(page).getByLabel('Group', { exact: true }).fill(`Printers ${key}`)
  await dialog(page).getByRole('option', { name: `Printers ${key}` }).click()
  await checkPage(page)
  await button(page, 'Save').click()
  await expect(dialog(page).getByText(`To: Printers ${key}`)).toBeVisible()

  await button(page, 'Add a rule').click()
  await dialog(page).getByLabel('Name', { exact: true }).fill('Second')
  await dialog(page).getByLabel('Person').fill('a')
  await dialog(page).getByRole('option').first().click()
  await button(page, 'Save').click()
  await button(page, 'Move up: Second').click()
  await expect(dialog(page).getByRole('listitem').first()).toContainText('Second')
  await expect(button(page, 'Move down: Second')).toBeFocused()
  await checkPage(page)

  // The rule shows whom it names, and can be deleted.
  await button(page, 'Printers').click()
  await expect(dialog(page).getByLabel('Group', { exact: true })).toHaveValue(`Printers ${key}`)
  await button(page, 'Cancel').click()
  await button(page, 'Second').click()
  await button(page, 'Delete').click()
  await expect(dialog(page).getByRole('listitem')).toHaveCount(1)

  const { result } = await post(`/api/now/table/${table}?sysparm_display_value=true`, { short_description: 'No paper' })
  expect(result.assignment_group.display_value).toBe(`Printers ${key}`)
})
