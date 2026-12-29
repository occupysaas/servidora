import { execFileSync } from 'node:child_process'
import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'
import { password } from './setup'

const dialog = (page: Page) => page.locator('dialog[open]').last()
const button = (page: Page, name: string | RegExp) => dialog(page).getByRole('button', { name, exact: true })
const unique = () => `${test.info().project.name}-${Date.now()}`

async function add(page: Page, table: string, data: Record<string, string>) {
  const reply = await page.request.post(`/api/now/table/${table}`, { data })
  expect(reply.status()).toBe(201)
  return (await reply.json()).result.sys_id as string
}

test('a change goes from its plan to its end', async ({ page, playwright, baseURL }) => {
  // Someone else assesses it, because nobody approves their own change.
  const email = `eve-${unique()}@example.com`
  execFileSync('../servidora', ['add-user', '-email', email, '-name', 'Eve Holm', '-admin'], { input: password })
  const eve = await playwright.request.newContext({ baseURL, storageState: { cookies: [], origins: [] } })
  const session = await eve.post('/api/servidora/1/session', { data: { email, password } })
  const id = (await session.json()).user.id
  const group = await add(page, 'sys_user_group', { name: `Network ${unique()}` })
  await add(page, 'sys_user_grmember', { user: id, group })
  const name = `Router ${unique()}`
  // Far away, so that nothing else is on that day.
  const day = `${3000 + (Date.now() % 6000)}-06-15`
  const times = { start_date: `${day} 10:00:00`, end_date: `${day} 12:00:00` }
  const change = await add(page, 'change_request', { short_description: name, assignment_group: group, implementation_plan: 'Swap it', backout_plan: 'Swap back', ...times })
  await add(page, 'change_request', { short_description: `Other ${name}`, assignment_group: group, ...times })

  await open(page, `/changes?month=${day.slice(0, 7)}`)
  await expect(page.getByRole('link', { name })).toHaveCount(2)
  await checkPage(page)
  await page.getByRole('link', { name }).filter({ hasNotText: 'Other' }).click()
  await expect(dialog(page).getByText('Same group or person')).toBeVisible()
  await button(page, 'Go on to: Assess').click()
  await expect(dialog(page).getByText(/^Risk: /)).toBeVisible()
  await checkPage(page)
  await button(page, 'Edit').click()
  await dialog(page).getByLabel('Risk', { exact: true }).selectOption('Low')
  await button(page, 'Save').click()
  await button(page, 'Go on to: Assess').click()
  await expect(dialog(page).getByText('Waiting for approval').first()).toBeVisible()

  for (const from of ['Assess', 'Authorize']) {
    const waiting = (await (await eve.get('/api/servidora/1/approvals')).json()).approvals.find((a: { name: string }) => a.name === name)
    expect((await eve.post(`/api/servidora/1/approvals/${waiting.id}`, { data: { approve: true } })).status(), from).toBe(204)
  }
  await page.reload()
  await button(page, 'New task').click()
  // The closed form for editing has the same labels.
  await expect(dialog(page).getByRole('heading').first()).toHaveText('New: Change task')
  await dialog(page).getByLabel('Short description').fill('Unplug the old one')
  await button(page, 'Save').click()
  await expect(button(page, 'Unplug the old one')).toBeVisible()
  await checkPage(page)
  await button(page, 'Go on to: Implement').click()
  await button(page, 'Go on to: Review').click()
  await expect(dialog(page).getByText('Close the tasks of the change first.')).toBeVisible()
  await button(page, 'Unplug the old one').click()
  await button(page, 'Edit').click()
  await dialog(page).getByLabel('State', { exact: true }).selectOption('Done')
  await button(page, 'Save').click()
  await expect(page.locator('dialog[open]')).toHaveCount(1)
  await page.goto(`/records/change_request?open=change_request/${change}`)
  await button(page, 'Go on to: Review').click()
  await button(page, 'Close the change').click()
  await button(page, 'Close the change').click()
  await expect(dialog(page).getByText('Enter a value.').first()).toBeVisible()
  await checkPage(page)
  await dialog(page).getByLabel('Result', { exact: true }).selectOption('Successful')
  await dialog(page).getByLabel('Notes on the result').fill('It works')
  await button(page, 'Close the change').click()
  await expect(dialog(page).getByText('It works')).toBeVisible()
  await expect(button(page, 'Cancel the change')).toHaveCount(0)
  await eve.dispose()
})

for (const [locale, theme] of [['de', 'dark'], ['he', 'light']] as const) {
  test(`changes in ${locale}, ${theme}`, async ({ page }) => {
    await open(page, '/changes', locale, theme)
    await checkPage(page)
  })
}

test('an administrator chooses who authorizes', async ({ page }) => {
  await open(page, '/changes')
  await page.getByRole('button', { name: 'Change who authorizes' }).click()
  await expect(dialog(page).getByLabel('Approver')).toBeVisible()
  await checkPage(page)
  await button(page, 'Cancel').click()
  await page.getByRole('button', { name: 'Next month' }).click()
  await expect(page).toHaveURL(/month=\d{4}-\d\d/)
  await page.getByRole('button', { name: 'Today' }).click()
  await expect(page).not.toHaveURL(/month=/)
})

test('a full day has a list of its own', async ({ page }) => {
  const day = `${3000 + (Date.now() % 6000)}-03-10`
  const name = `Full ${unique()}`
  for (let i = 0; i < 5; i++) await add(page, 'change_request', { short_description: `${name} ${i}`, start_date: `${day} 12:00:00`, end_date: `${day} 13:00:00` })
  await open(page, `/changes?month=${day.slice(0, 7)}`)
  await page.getByRole('button', { name: /^2 more on .*March 10/ }).click()
  await expect(dialog(page).getByRole('link')).toHaveCount(5)
  await checkPage(page)
  await dialog(page).getByRole('link', { name: `${name} 4` }).click()
  await expect(dialog(page).getByRole('heading').first()).toContainText('CHG')
})
