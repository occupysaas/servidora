import { execFileSync } from 'node:child_process'
import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'
import { password } from './setup'

const dialog = (page: Page) => page.locator('dialog[open]').last()
const button = (page: Page, name: string) => dialog(page).getByRole('button', { name, exact: true })
const unique = () => `${test.info().project.name}-${Date.now()}`

async function add(page: Page, table: string, data: Record<string, string>) {
  const reply = await page.request.post(`/api/now/table/${table}`, { data })
  expect(reply.status()).toBe(201)
  return (await reply.json()).result.sys_id as string
}

test('an item waits until someone approves it', async ({ page, playwright, baseURL }) => {
  const name = `Phone ${unique()}`
  const id = await add(page, 'sc_cat_item', { name })
  await page.request.put(`/api/servidora/1/catalog/${id}/questions`, { data: { questions: [{ name: 'why', label: 'Why', type: 'text' }] } })
  await open(page, `/catalog?item=${id}`)
  await button(page, 'Change who approves').click()
  await dialog(page).getByLabel('Approver').selectOption('A person')
  await button(page, 'Save').click()
  await expect(dialog(page).getByText('Enter a value.')).toBeVisible()
  await dialog(page).getByLabel('A person', { exact: true }).fill('Ada Bello')
  await dialog(page).getByRole('option').filter({ visible: true }).first().click()
  await checkPage(page)
  await button(page, 'Save').click()
  await expect(dialog(page)).toContainText(name)
  // Earlier runs on the same database left others with this name.
  const me = await (await page.request.get('/api/servidora/1/session')).json()
  const rule = { who: 'person', id: (me.user ?? me).id }
  expect((await page.request.put(`/api/servidora/1/catalog/${id}/approval`, { data: { approval: rule } })).ok()).toBe(true)

  // Someone else asks, because nobody answers their own request.
  const email = `bo-${unique()}@example.com`
  execFileSync('../servidora', ['add-user', '-email', email, '-name', 'Bo Lind'], { input: password })
  const bo = await playwright.request.newContext({ baseURL, storageState: { cookies: [], origins: [] } })
  expect((await bo.post('/api/servidora/1/session', { data: { email, password } })).ok()).toBe(true)
  const request = async (why: string) => {
    const reply = await bo.post('/api/servidora/1/requests', { data: { items: [{ item: id, answers: { why } }] } })
    expect(reply.status()).toBe(201)
    return (await reply.json()).id as string
  }
  const refused = await request('Mine is old')
  await page.goto('/approvals')
  await checkPage(page)
  await page.getByRole('button', { name }).click()
  await expect(dialog(page).getByText('Mine is old')).toBeVisible()
  await button(page, 'Refuse').click()
  await expect(dialog(page).getByText('Say why you refuse.')).toBeVisible()
  await checkPage(page)
  await dialog(page).getByLabel('Reason').fill('It still works')
  await button(page, 'Refuse').click()
  await expect(page.locator('dialog[open]')).toHaveCount(0)
  await expect(page.getByRole('button', { name })).toHaveCount(0)

  const approved = await request('It broke')
  await page.reload()
  await page.getByRole('button', { name }).click()
  await button(page, 'Approve').click()
  await expect(page.locator('dialog[open]')).toHaveCount(0)
  await page.getByRole('tab', { name: 'Answered' }).click()
  await expect(page.getByRole('button', { name })).toHaveCount(2)
  await checkPage(page)
  await page.goto(`/requests?open=${refused}`)
  await expect(dialog(page).getByText('It still works')).toBeVisible()
  await checkPage(page)
  await page.goto(`/requests?open=${approved}`)
  await expect(dialog(page).getByText('Approved')).toBeVisible()
  await bo.dispose()

  await page.goto('/log')
  await page.getByRole('row').filter({ hasText: name }).getByRole('button').first().click()
  await expect(dialog(page).getByRole('heading')).toHaveText('Who approves changed')
  await button(page, 'Undo').click()
  await button(page, 'Undo').click()
  await expect(page.locator('dialog[open]')).toHaveCount(0)
})

test('a link from an email works without signing in', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL, storageState: { cookies: [], origins: [] } })
  const page = await context.newPage()
  // Only the server knows links, so the answers are made up here. Its own tests use real ones.
  const approval = {
    id: '1', number: 'RITM1', name: 'Phone', openedBy: 'Bo Lind', approver: 'Ada Bello', state: 'requested', askedAt: '2027-01-31T09:00:00Z', reason: '', decidedBy: '', canAnswer: true,
    subject: { number: 'RITM1', name: 'Phone', openedBy: 'Bo Lind', requestedFor: 'Bo Lind', facts: [{ label: 'Why', type: 'text', value: 'It broke' }] },
  }
  const sent: unknown[] = []
  await page.route('**/api/servidora/1/approval-link', (route) => route.fulfill({ json: approval }))
  await page.route('**/api/servidora/1/approval-link/answer', (route) => {
    sent.push(route.request().postDataJSON())
    return route.fulfill({ status: 204 })
  })
  await open(page, '/approve#secret')
  await expect(page.getByText('It broke')).toBeVisible()
  await checkPage(page)
  expect(sent).toEqual([])
  await page.getByRole('button', { name: 'Approve', exact: true }).click()
  await expect(page.getByText('You approved this')).toBeVisible()
  expect(sent).toEqual([{ token: 'secret', approve: true, reason: '' }])
  await checkPage(page)
  await page.unrouteAll()
  await page.reload()
  await expect(page.getByText('This link has ended')).toBeVisible()
  await checkPage(page)
  await context.close()
})

test('someone chooses who answers while they are away', async ({ browser, baseURL }) => {
  // Their own account, because other tests run next to this one.
  const context = await browser.newContext({ baseURL, storageState: { cookies: [], origins: [] } })
  const page = await context.newPage()
  const mine = `di-${unique()}@example.com`
  execFileSync('../servidora', ['add-user', '-email', mine, '-name', 'Di Roth'], { input: password })
  expect((await page.request.post('/api/servidora/1/session', { data: { email: mine, password } })).ok()).toBe(true)
  const email = `cy-${unique()}@example.com`
  execFileSync('../servidora', ['add-user', '-email', email, '-name', `Cy ${email}`], { input: password })
  await open(page, '/account')
  await page.getByRole('button', { name: 'Choose someone' }).click()
  await dialog(page).getByLabel('Who answers for you').fill(email)
  await dialog(page).getByRole('option').filter({ visible: true }).first().click()
  await button(page, 'Save').click()
  await expect(dialog(page).getByText('Enter a value.')).toBeVisible()
  await dialog(page).getByLabel('Last day').fill('2099-01-31')
  await checkPage(page)
  await button(page, 'Save').click()
  await expect(page.getByText(`Cy ${email}`)).toBeVisible()
  await checkPage(page)
  await context.close()
})
