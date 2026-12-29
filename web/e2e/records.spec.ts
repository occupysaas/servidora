import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'

const dialog = (page: Page) => page.locator('dialog[open]').last()
const button = (page: Page, name: string) => dialog(page).getByRole('button', { name, exact: true })
// Different for each test and project, because they share a database.
const unique = () => `${test.info().project.name} ${Date.now()}`

async function add(page: Page, title: string) {
  const reply = await page.request.post('/api/now/table/task', { data: { short_description: title } })
  expect(reply.status()).toBe(201)
  return (await reply.json()).result as { sys_id: string; number: string }
}

test('someone adds, changes and deletes a task', async ({ page }) => {
  const title = `Printer ${unique()}`
  await open(page, '/')
  await page.getByRole('main').getByRole('link', { name: 'Task', exact: true }).click()
  await expect(page).toHaveTitle('Task · Servidora')
  await page.getByRole('button', { name: 'Create' }).click()
  await dialog(page).getByLabel('Short description').fill(title)
  await dialog(page).getByLabel('Priority').selectOption('High')
  await dialog(page).getByLabel('Due').fill('2027-01-31T09:30')
  // Typed text isn't a person until one is chosen.
  await dialog(page).getByLabel('Assigned to').fill('ada')
  await dialog(page).getByRole('listbox', { name: 'Assigned to' }).getByRole('option').first().click()
  await dialog(page).getByLabel('Work notes').fill('First note')
  await button(page, 'Save').click()

  // The new task opens by itself.
  await expect(dialog(page).getByRole('heading')).toContainText(/TASK\d{7}/)
  await expect(dialog(page).getByText(title)).toBeVisible()
  await expect(dialog(page).getByText('First note')).toBeVisible()
  await expect(dialog(page).getByText('Jan 31, 2027, 9:30')).toBeVisible()
  await expect(dialog(page).getByRole('button', { name: 'Ada Bello' }).first()).toBeVisible()

  await button(page, 'Edit').click()
  await dialog(page).getByLabel('Short description').fill(`${title} again`)
  // Escape asks before it throws something away.
  await page.keyboard.press('Escape')
  await button(page, 'Keep editing').click()
  await button(page, 'Save').click()
  await expect(dialog(page).getByText(`${title} again`)).toBeVisible()

  // The change went to this task and didn't make another.
  const found = await page.request.get('/api/now/table/task', { params: { sysparm_query: `short_descriptionLIKE${title}` } })
  expect((await found.json()).result.map((r: { short_description: string }) => r.short_description)).toEqual([`${title} again`])

  await button(page, 'Delete').click()
  await expect(dialog(page).getByText('can’t be undone')).toBeVisible()
  await button(page, 'Delete').click()
  await expect(page.locator('dialog[open]')).toHaveCount(0)
  await expect(page.getByText(`${title} again`)).toHaveCount(0)
})

test('someone filters, sorts and saves a list', async ({ page }) => {
  const title = `Router ${unique()}`
  await add(page, `${title} A`)
  await add(page, `${title} B`)
  await add(page, 'Something else')
  await open(page, '/records/task')
  await page.getByRole('button', { name: 'Filter' }).click()
  await dialog(page).getByLabel('Field').selectOption('Short description')
  await button(page, 'Apply').click()
  await expect(dialog(page).getByText('Enter a value.')).toBeVisible()
  await dialog(page).getByLabel('Value').fill(title)
  await button(page, 'Apply').click()
  const rows = page.locator('tbody tr')
  await expect(rows).toHaveCount(2)
  const header = page.getByRole('columnheader', { name: 'Short description' })
  await header.getByRole('button').click()
  await expect(header).toHaveAttribute('aria-sort', 'ascending')
  await expect(rows.first()).toContainText(`${title} A`)
  await expect(header.getByRole('button')).toBeFocused()
  await header.getByRole('button').click()
  await expect(rows.first()).toContainText(`${title} B`)

  const menu = page.getByRole('button', { name: 'List actions' })
  await menu.click()
  await page.getByRole('menuitem', { name: 'Columns' }).click()
  await dialog(page).getByLabel('Priority').uncheck()
  await dialog(page).getByLabel('Created by').check()
  await button(page, 'Apply').click()
  await expect(page.getByRole('columnheader', { name: 'Created by' })).toBeVisible()
  await expect(page.getByRole('columnheader', { name: 'Priority' })).toHaveCount(0)

  await menu.click()
  await page.getByRole('menuitem', { name: 'Save as a new list' }).click()
  await dialog(page).getByLabel('Name').fill(title)
  await button(page, 'Save').click()
  await expect(page.getByLabel('List', { exact: true }).locator('option:checked')).toHaveText(title)
  await page.reload()
  await expect(rows).toHaveCount(2)
  await expect(rows.first()).toContainText(`${title} B`)
  await expect(page.getByRole('columnheader', { name: 'Created by' })).toBeVisible()

  await menu.click()
  await page.getByRole('menuitem', { name: 'Delete this list' }).click()
  await button(page, 'Delete').click()
  await expect(page.locator('dialog[open]')).toHaveCount(0)
  await expect(page.locator('option', { hasText: title })).toHaveCount(0)
})

test('a record shows what points to it, and links lead on and back', async ({ page }) => {
  const title = `Parent ${unique()}`
  const parent = await add(page, title)
  const child = await (await page.request.post('/api/now/table/task', { data: { short_description: 'Child', parent: parent.sys_id } })).json()
  await open(page, '/records/task')
  await page.getByLabel('Find by name').fill(parent.number.toLowerCase())
  await page.getByRole('option', { name: parent.number, exact: true }).click()
  await expect(dialog(page).getByText(title)).toBeVisible()
  await dialog(page).getByRole('tab', { name: 'Related records' }).click()
  await dialog(page).getByRole('button', { name: child.result.number }).click()
  await expect(dialog(page).getByRole('heading')).toContainText(child.result.number)
  await dialog(page).getByRole('button', { name: parent.number }).click()
  await expect(dialog(page).getByText(title)).toBeVisible()
  await page.goBack()
  await page.goBack()
  await expect(dialog(page).getByRole('tab', { name: 'Related records' })).toHaveAttribute('aria-selected', 'true')
  await expect(dialog(page).getByRole('button', { name: child.result.number })).toBeVisible()
  await page.goForward()
  await expect(dialog(page).getByRole('heading')).toContainText(child.result.number)
  // Only the X and Escape close it.
  await page.mouse.click(2, 2)
  await expect(dialog(page)).toBeVisible()
  await button(page, 'Close').click()
  await expect(page.locator('dialog[open]')).toHaveCount(0)
})

test('the back button asks before it throws away what was typed', async ({ page }) => {
  const { sys_id: id } = await add(page, `Draft ${unique()}`)
  await open(page, `/records/task?open=task/${id}`)
  await dialog(page).getByRole('button', { name: 'Ada Bello' }).first().click()
  await expect(dialog(page).getByRole('heading')).toContainText('Person')
  await button(page, 'Edit').click()
  await dialog(page).getByLabel('Name').fill('Someone else')
  await page.goBack()
  await button(page, 'Keep editing').click()
  await expect(dialog(page).getByLabel('Name')).toHaveValue('Someone else')
  // The browser had gone back already. The router puts the address right first.
  await expect(page).toHaveURL(/open=sys_user/)
  await page.goBack()
  await button(page, 'Discard').click()
  await expect(dialog(page).getByRole('heading')).toContainText('TASK')
  await expect(button(page, 'Edit')).toBeVisible()
})

test('nothing typed while saving gets lost', async ({ page }) => {
  const { sys_id: id } = await add(page, `Slow ${unique()}`)
  await open(page, `/records/task?open=task/${id}`)
  await button(page, 'Edit').click()
  const field = dialog(page).getByLabel('Short description')
  await field.fill('Toner is empty')
  let answer = () => {}
  await page.route('**/api/now/table/task/*', async (route) => {
    if (route.request().method() === 'PATCH') await new Promise<void>((resolve) => (answer = resolve))
    await route.fallback()
  })
  await field.press('Enter')
  await expect(button(page, 'Saving…')).toBeVisible()
  await page.keyboard.type('lost')
  await page.keyboard.press('Escape')
  await expect(field).toHaveValue('Toner is empty')
  answer()
  await expect(button(page, 'Edit')).toBeVisible()
  await expect(dialog(page).getByText('Toner is empty', { exact: true })).toBeVisible()
})

test('a list has pages', async ({ page }) => {
  const title = `Many ${unique()}`
  await Promise.all(Array.from({ length: 51 }, (_, i) => add(page, `${title} ${i}`)))
  await open(page, `/records/task?query=${encodeURIComponent(`short_descriptionLIKE${title}`)}`)
  await expect(page.getByText('1–50 of 51')).toBeVisible()
  await page.getByRole('button', { name: 'Next' }).focus()
  await page.keyboard.press('Enter')
  await expect(page.locator('tbody tr')).toHaveCount(1)
  await expect(page.getByRole('button', { name: 'Next' })).toBeDisabled()
  await expect(page.getByRole('button', { name: 'Previous' })).toBeFocused()
  await page.goBack()
  await expect(page.locator('tbody tr')).toHaveCount(50)
})

test('says when there is no such table or record', async ({ page }) => {
  await page.goto('/records/nothing')
  await expect(page.getByText('This table doesn’t exist, or you can’t see it.')).toBeVisible()
  await page.goto('/records/task?open=task/00000000000000000000000000000000')
  await expect(dialog(page).getByText('This record doesn’t exist, or you can’t see it.')).toBeVisible()
})

for (const [locale, theme] of [['en', 'dark'], ['de', 'light'], ['he', 'light']] as const) {
  test(`records in ${locale}, ${theme}`, async ({ page }) => {
    const { sys_id: id } = await add(page, `Looks ${unique()}`)
    await open(page, '/records/task', locale, theme)
    await expect(page.locator('tbody tr').first()).toBeVisible()
    await checkPage(page)
    const actions = page.locator('[data-form-row]').first().locator('button')
    await actions.filter({ hasText: /./ }).first().click()
    await dialog(page).locator('form button').last().click()
    await expect(dialog(page).locator('[data-form-row]')).toHaveCount(2)
    await checkPage(page)
    await page.keyboard.press('Escape')
    await page.locator('main h1 + button').click()
    await expect(dialog(page).locator('input').first()).toBeVisible()
    await checkPage(page)
    await page.goto(`/records/task?open=task/${id}`)
    await expect(dialog(page).locator('dl').first()).toBeVisible()
    await checkPage(page)
    await dialog(page).getByRole('tab').nth(-2).click()
    await expect(dialog(page).locator('select').first()).toBeVisible()
    await checkPage(page)
  })
}

test('a record shows who changed what', async ({ page }) => {
  const title = `History ${unique()}`
  const { sys_id: id } = await add(page, title)
  await open(page, `/records/task?open=task/${id}&tab=history`)
  await expect(dialog(page).getByText('Nothing has changed')).toBeVisible()
  await page.request.patch(`/api/now/table/task/${id}`, { data: { short_description: `${title} again`, priority: '2' } })
  await page.reload()
  const change = dialog(page).getByRole('tabpanel', { name: 'History' }).getByRole('listitem')
  await expect(change).toHaveCount(1)
  await expect(change).toContainText('@example.com')
  await expect(change.getByRole('deletion').filter({ hasText: 'Medium' })).toBeVisible()
  await expect(change.getByRole('insertion').filter({ hasText: 'High' })).toBeVisible()
  await checkPage(page)

  for (let i = 0; i < 50; i++) await page.request.patch(`/api/now/table/task/${id}`, { data: { short_description: String(i) } })
  await page.reload()
  await expect(change).toHaveCount(50)
  await button(page, 'Older').click()
  await expect(change).toHaveCount(1)
  await expect(button(page, 'Newer')).toBeFocused()
  await button(page, 'Newer').click()
  await expect(change).toHaveCount(50)
})

test('administrators find deleted records in the log', async ({ page }) => {
  const title = `Gone ${unique()}`
  const { sys_id: id, number } = await add(page, title)
  await page.request.delete(`/api/now/table/task/${id}`)
  await open(page, '/log')
  const row = page.getByRole('row').filter({ hasText: number })
  await expect(row).toContainText('Record deleted')
  await checkPage(page)
  await row.getByRole('button').click()
  await expect(dialog(page).getByText(id)).toBeVisible()
  await checkPage(page)
})
