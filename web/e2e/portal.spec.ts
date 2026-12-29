import { execFileSync } from 'node:child_process'
import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'
import { password } from './setup'

const dialog = (page: Page) => page.locator('dialog[open]').last()
const button = (page: Page, name: string) => dialog(page).getByRole('button', { name, exact: true })
const unique = () => `${test.info().project.name}-${Date.now()}-${Math.floor(Math.random() * 10000)}`

async function add(page: Page, table: string, data: Record<string, unknown>) {
  const reply = await page.request.post(`/api/now/table/${table}`, { data })
  expect(reply.status()).toBe(201)
  return (await reply.json()).result.sys_id as string
}

test('non-staff requester uses the self-service portal end to end with strict isolation', async ({ page, browser }) => {
  const tag = unique()
  const meiEmail = `mei-portal-${tag}@example.com`
  const boEmail = `bo-portal-${tag}@example.com`
  execFileSync('../servidora', ['add-user', '-email', meiEmail, '-name', 'Mei Portal'], { input: password })
  execFileSync('../servidora', ['add-user', '-email', boEmail, '-name', 'Bo Portal'], { input: password })

  const origin = new URL((await page.request.get('/healthz')).url()).origin
  // The requester has the same window as the project, so also that of a phone.
  const { viewport, isMobile, hasTouch, deviceScaleFactor, userAgent } = test.info().project.use
  const meiCtx = await browser.newContext({ viewport, isMobile, hasTouch, deviceScaleFactor, userAgent, baseURL: origin, storageState: { cookies: [], origins: [] } })
  const boCtx = await browser.newContext({ baseURL: origin, storageState: { cookies: [], origins: [] } })
  try {
    // Look up Mei's ID so admin can assign an approval to her.
    const meiSignIn = await meiCtx.request.post('/api/servidora/1/session', { data: { email: meiEmail, password } })
    expect(meiSignIn.status()).toBe(200)
    const meiID = ((await meiSignIn.json()).user as { id: string }).id

    // Prepare catalog items: one to order, one requiring Mei's approval.
    const dockName = `Laptop Dock ${tag}`
    const dockID = await add(page, 'sc_cat_item', { name: dockName, short_description: 'USB-C desk dock', active: true })
    expect((await page.request.put(`/api/servidora/1/catalog/${dockID}/questions`, {
      data: { questions: [{ name: 'reason', label: 'Reason', type: 'text', mandatory: true }] },
    })).ok()).toBe(true)

    const monitorName = `Monitor ${tag}`
    const monitorID = await add(page, 'sc_cat_item', { name: monitorName, active: true })
    expect((await page.request.put(`/api/servidora/1/catalog/${monitorID}/approval`, {
      data: { approval: { who: 'person', id: meiID } },
    })).ok()).toBe(true)

    // Bo opens a private incident (Mei must never see it) and requests Monitor (waiting for Mei's approval).
    expect((await boCtx.request.post('/api/servidora/1/session', { data: { email: boEmail, password } })).status()).toBe(200)
    expect((await boCtx.request.post('/api/servidora/1/portal/incidents', {
      data: { shortDescription: `Bo private outage ${tag}` },
    })).status()).toBe(201)
    expect((await boCtx.request.post('/api/servidora/1/requests', {
      data: { items: [{ item: monitorID, answers: {} }] },
    })).status()).toBe(201)

    // Mei signs in through the UI -> lands directly on /portal with zero staff chrome.
    const meiPage = await meiCtx.newPage()
    await meiPage.request.delete('/api/servidora/1/session')
    await open(meiPage, '/sign-in')
    await meiPage.getByLabel('Email address').fill(meiEmail)
    await meiPage.getByLabel('Password').fill(password)
    await meiPage.getByRole('button', { name: 'Sign in', exact: true }).click()
    await expect(meiPage).toHaveURL(/\/portal$/)
    await expect(meiPage.getByRole('heading', { name: 'Self-service portal' })).toBeVisible()

    // Zero staff navigation anywhere on the page.
    await expect(meiPage.getByRole('link', { name: 'Work queue' })).toHaveCount(0)
    await expect(meiPage.getByRole('link', { name: 'Changes' })).toHaveCount(0)
    await expect(meiPage.getByRole('link', { name: 'Tables' })).toHaveCount(0)
    await expect(meiPage.getByRole('link', { name: 'Staff workspace' })).toHaveCount(0)
    await expect(meiPage.getByText('No tickets yet')).toBeVisible()
    await expect(meiPage.getByText(`Bo private outage ${tag}`)).toHaveCount(0)
    await checkPage(meiPage)

    // 1. Report a problem with validation + creation.
    await meiPage.getByRole('button', { name: 'Report a problem', exact: true }).first().click()
    await button(meiPage, 'Submit problem').click()
    await expect(dialog(meiPage).getByText('Enter a short summary of the problem.')).toBeVisible()
    await dialog(meiPage).getByLabel('What is the problem?').fill(`VPN drops ${tag}`)
    await dialog(meiPage).getByLabel('Category').selectOption('network')
    await dialog(meiPage).getByLabel('Urgency').selectOption('1')
    await dialog(meiPage).getByLabel('Details').fill('Disconnects every 10 minutes on Wi-Fi.')
    await checkPage(meiPage)
    await button(meiPage, 'Submit problem').click()

    // Newly created incident opens directly in the portal modal.
    const incDialog = dialog(meiPage)
    await expect(incDialog).toContainText(`VPN drops ${tag}`)
    await expect(incDialog).toContainText('Network')
    await expect(incDialog).toContainText('High')
    const openParam = new URL(meiPage.url()).searchParams.get('open') ?? ''
    const incID = openParam.replace('incident/', '')
    expect(incID).toMatch(/^[0-9a-f]{32}$/)

    // Staff adds an internal work note, public comment, internal file, and public file.
    expect((await page.request.post(`/api/servidora/1/records/incident/${incID}/journal`, {
      data: { field: 'work_notes', body: 'PORTAL_SECRET_STAFF_WORK_NOTE' },
    })).status()).toBe(201)
    expect((await page.request.post(`/api/servidora/1/records/incident/${incID}/journal`, {
      data: { field: 'comments', body: 'Checking your VPN gateway now.' },
    })).status()).toBe(201)
    expect((await page.request.post(`/api/servidora/1/records/incident/${incID}/files`, {
      multipart: {
        file: { name: 'fix-steps.txt', mimeType: 'text/plain', buffer: Buffer.from('Restart VPN client\n') },
      },
    })).status()).toBe(201)
    expect((await page.request.post(`/api/servidora/1/records/incident/${incID}/files`, {
      multipart: {
        file: { name: 'router-secret.txt', mimeType: 'text/plain', buffer: Buffer.from('SECRET_KEY\n') },
        internal: 'true',
      },
    })).status()).toBe(201)

    // Reload the incident dialog: Mei sees ONLY requester-visible comment and public file.
    await meiPage.reload()
    const reloaded = dialog(meiPage)
    await expect(reloaded.getByText('Checking your VPN gateway now.')).toBeVisible()
    await expect(reloaded.getByText('fix-steps.txt')).toBeVisible()
    await expect(reloaded.getByText('PORTAL_SECRET_STAFF_WORK_NOTE')).toHaveCount(0)
    await expect(reloaded.getByText('router-secret.txt')).toHaveCount(0)
    await expect(reloaded.getByText('Staff only')).toHaveCount(0)
    await expect(reloaded.getByText('Work notes')).toHaveCount(0)

    // A comment that isn't posted yet doesn't get lost by closing.
    await reloaded.getByLabel('Add a comment').fill('Half a thought')
    await reloaded.getByRole('button', { name: 'Close', exact: true }).click()
    await expect(reloaded.getByText('Discard your changes?')).toBeVisible()
    await button(meiPage, 'Keep editing').click()

    // Mei posts a reply comment and attaches a file.
    await reloaded.getByLabel('Add a comment').fill('Still dropping after restart.')
    await button(meiPage, 'Post comment').click()
    await expect(reloaded.getByText('Still dropping after restart.')).toBeVisible()

    await reloaded.getByLabel('Attach a file').setInputFiles({
      name: 'my-vpn.log',
      mimeType: 'text/plain',
      buffer: Buffer.from('disconnect error 412\n'),
    })
    await button(meiPage, 'Attach file').click()
    await expect(reloaded.getByText('my-vpn.log')).toBeVisible()
    await checkPage(meiPage)
    await reloaded.getByRole('button', { name: 'Close', exact: true }).click()

    // 2. Browse service catalog and submit a request inside /portal.
    await meiPage.getByRole('tab', { name: 'Service catalog' }).click()
    await meiPage.getByLabel('Find something').fill(dockName)
    await meiPage.getByRole('button', { name: new RegExp(dockName) }).click()
    const itemDialog = dialog(meiPage)
    await expect(itemDialog.getByText('Change the questions')).toHaveCount(0)
    await itemDialog.getByLabel('Reason (required)', { exact: true }).fill('New workstation setup')
    await button(meiPage, 'Request').click()

    // Request detail modal opens right inside /portal.
    await expect(meiPage).toHaveURL(/\/portal\?open=request%2F|\/portal\?open=request\//)
    await expect(dialog(meiPage).getByText('New workstation setup')).toBeVisible()
    await checkPage(meiPage)
    await dialog(meiPage).getByRole('button', { name: 'Close', exact: true }).click()

    // 3. Search and filter My tickets (type + status + text).
    await expect(meiPage.getByRole('button', { name: new RegExp(`VPN drops ${tag}`) })).toBeVisible()
    await expect(meiPage.getByRole('button', { name: new RegExp(dockName) })).toBeVisible()

    await meiPage.getByLabel('Type').selectOption('incident')
    await expect(meiPage.getByRole('button', { name: new RegExp(`VPN drops ${tag}`) })).toBeVisible()
    await expect(meiPage.getByRole('button', { name: new RegExp(dockName) })).toHaveCount(0)

    await meiPage.getByLabel('Type').selectOption('')
    await meiPage.getByLabel('Find a ticket').fill(`VPN drops ${tag}`)
    await expect(meiPage.getByRole('button', { name: new RegExp(`VPN drops ${tag}`) })).toBeVisible()
    await expect(meiPage.getByRole('button', { name: new RegExp(dockName) })).toHaveCount(0)

    // Staff closes Mei's incident -> Status=Closed finds it, Status=Open hides it.
    expect((await page.request.patch(`/api/now/table/incident/${incID}`, {
      data: { state: '7', close_code: 'solved_permanently', close_notes: 'Updated VPN certificate.' },
    })).ok()).toBe(true)
    await meiPage.getByLabel('Find a ticket').fill('')
    await meiPage.getByLabel('Status').selectOption('closed')
    await expect(meiPage.getByRole('button', { name: new RegExp(`VPN drops ${tag}`) })).toBeVisible()
    await meiPage.getByLabel('Status').selectOption('open')
    await expect(meiPage.getByRole('button', { name: new RegExp(dockName) })).toBeVisible()
    await expect(meiPage.getByRole('button', { name: new RegExp(`VPN drops ${tag}`) })).toHaveCount(0)

    // 4. Answer a pending approval inside the portal Approvals tab.
    await meiPage.getByRole('tab', { name: /Approvals/ }).click()
    await meiPage.getByRole('button', { name: new RegExp(monitorName) }).click()
    await button(meiPage, 'Approve').click()
    await expect(meiPage.locator('dialog[open]')).toHaveCount(0)
    await meiPage.getByLabel('Show approvals').selectOption('answered')
    await expect(meiPage.getByRole('button', { name: new RegExp(monitorName) })).toContainText('Approved')
    await checkPage(meiPage)
  } finally {
    await meiCtx.close()
    await boCtx.close()
  }
})

for (const [locale, theme] of [['de', 'dark'], ['he', 'light'], ['he', 'dark']] as const) {
  test(`portal layout, contrast and RTL in ${locale}, ${theme}`, async ({ page }) => {
    await open(page, '/portal', locale, theme)
    await expect(page.locator('main h1')).toBeVisible()
    await checkPage(page)
  })
}
