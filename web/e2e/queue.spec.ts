import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'

const dialog = (page: Page) => page.locator('dialog[open]').last()

test('someone takes work and passes it on', async ({ page }) => {
  const key = `${test.info().project.name}${Date.now()}`
  await open(page, '/')
  const headers = { Origin: new URL(page.url()).origin }
  const add = async (table: string, data: object) => {
    const reply = await page.request.post(`/api/now/table/${table}`, { data, headers })
    expect(reply.status()).toBe(201)
    return (await reply.json()).result.sys_id as string
  }
  const me = (await (await page.request.get('/api/servidora/1/session')).json()).user.id as string
  const group = await add('sys_user_group', { name: `Queue ${key}` })
  const other = await add('sys_user_group', { name: `Other ${key}` })
  await add('sys_user_grmember', { user: me, group })
  const id = await add('incident', { short_description: `Late ${key}`, assignment_group: group, due_date: '2020-01-01 10:00:00', impact: '1', urgency: '1' })
  await add('incident', { short_description: `Closed ${key}`, assignment_group: group, state: '7' })
  const number = (await (await page.request.get(`/api/now/table/incident/${id}`)).json()).result.number as string

  await open(page, '/queue?view=groups')
  const line = page.getByRole('row').filter({ hasText: `Late ${key}` })
  await expect(line).toBeVisible()
  await expect(page.getByText(`Closed ${key}`)).toHaveCount(0)
  await checkPage(page)
  await page.getByRole('tab', { name: /^Overdue \(\d+\)$/ }).click()
  await expect(line).toBeVisible()

  // Someone else takes it while the page still shows it as free.
  const mei = await add('sys_user', { name: `Mei ${key}`, email: `mei-${key}@example.com` })
  const give = (person: string) => page.request.patch(`/api/now/table/incident/${id}`, { data: { assigned_to: person }, headers })
  await give(mei)
  await page.getByRole('button', { name: `Take it: ${number}` }).click()
  await expect(page.getByRole('alert').filter({ hasText: `Mei ${key}` })).toContainText('Someone else was faster.')
  await expect(line).toContainText(`Mei ${key}`)
  await page.getByRole('button', { name: `Take it: ${number}` }).click()
  await expect(page.getByRole('status').filter({ hasText: 'is yours now.' })).toContainText(number)
  await expect(page.getByRole('button', { name: `Take it: ${number}` })).toHaveCount(0)
  await expect(page.locator('main h1')).toBeFocused()
  await page.getByRole('tab', { name: /^Mine/ }).click()
  await expect(line).toBeVisible()
  await checkPage(page)

  await page.getByRole('button', { name: `Give to…: ${number}` }).click()
  await expect(dialog(page).getByLabel('Group', { exact: true })).toHaveValue(`Queue ${key}`)
  await dialog(page).getByLabel('Group', { exact: true }).fill(`Other ${key}`)
  await dialog(page).getByRole('option', { name: `Other ${key}` }).click()
  await dialog(page).getByRole('button', { name: 'Clear: Person' }).click()
  await checkPage(page)
  await dialog(page).getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'was passed on.' })).toContainText(number)
  await expect(line).toHaveCount(0)
  const { result } = await (await page.request.get(`/api/now/table/incident/${id}?sysparm_exclude_reference_link=true`)).json()
  expect([result.assignment_group, result.assigned_to]).toEqual([other, ''])

  // A task that was closed meanwhile isn't assigned any more.
  const gone = await add('incident', { short_description: `Gone ${key}`, assignment_group: group })
  await page.getByRole('tab', { name: /^My groups/ }).click()
  const old = page.getByRole('row').filter({ hasText: `Gone ${key}` })
  await expect(old).toBeVisible()
  await page.request.delete(`/api/now/table/incident/${gone}`, { headers })
  await old.getByRole('button', { name: /^Take it/ }).click()
  await expect(page.getByText('The task is closed or was deleted meanwhile.')).toBeVisible()
  await expect(old).toHaveCount(0)
})

for (const [locale, theme] of [['de', 'dark'], ['he', 'light']] as const) {
  test(`the work queue in ${locale}, ${theme}`, async ({ page }) => {
    await open(page, '/', locale, theme)
    const me = (await (await page.request.get('/api/servidora/1/session')).json()).user.id as string
    const title = `Drucker ${test.info().project.name}${Date.now()}`
    await page.request.post('/api/now/table/task', { data: { short_description: title, assigned_to: me, due_date: '2030-01-01 10:00:00' }, headers: { Origin: new URL(page.url()).origin } })
    await page.goto('/queue')
    await expect(page.getByRole('row').filter({ hasText: title })).toBeVisible()
    await checkPage(page)
  })
}
