import { execFileSync } from 'node:child_process'
import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'
import { password } from './setup'

const dialog = (page: Page) => page.locator('dialog[open]').last()
const unique = () => `${test.info().project.name}-${Date.now()}-${Math.floor(Math.random() * 10000)}`

test('administrators configure email, edit templates, ingest inbound email, and inspect activity', async ({ page, browser }) => {
  const tag = unique()
  const callerEmail = `caller-${tag}@example.com`
  execFileSync('../servidora', ['add-user', '-email', callerEmail, '-name', 'Email Caller'], { input: password })

  // 1. Admin opens Email settings page, enables email, sets Reply-To and saves.
  await open(page, '/email')
  await expect(page.getByRole('heading', { name: 'Email', exact: true })).toBeVisible()
  await page.getByLabel('Enable service-desk email').check()
  await page.getByLabel('Reply-To address').fill('support@example.com')
  await page.getByLabel('Mail server that checks senders').fill('mx.example.com')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByText('Email settings saved.')).toBeVisible()
  await checkPage(page)

  // 2. Generate inbound webhook bearer token and copy from one-time modal.
  const rotateBtn = page.getByRole('button', { name: /^(Generate|Rotate) token$/ })
  await rotateBtn.click()
  const tokenDialog = dialog(page)
  await expect(tokenDialog).toBeVisible()
  const token = (await tokenDialog.locator('[data-inbound-token]').textContent())?.trim() ?? ''
  expect(token).toMatch(/^servidora_in_/)
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write'])
  await tokenDialog.getByRole('button', { name: 'Copy token' }).click()
  await expect(tokenDialog.getByText('Copied.')).toBeVisible()
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(token)
  await tokenDialog.getByRole('button', { name: 'Close', exact: true }).last().click()
  await expect(tokenDialog).toBeHidden()

  // 3. Edit a notification template via Templates tab modal.
  await page.getByRole('tab', { name: 'Templates' }).click()
  await expect(page.getByRole('button', { name: 'Incident created' })).toBeVisible()
  await checkPage(page)

  await page.getByRole('button', { name: 'Incident created' }).click()
  const tmplDialog = dialog(page)
  await expect(tmplDialog).toBeVisible()
  const newSubject = `[${tag}] [{number}] {short_description}`
  await tmplDialog.getByLabel('Subject').fill(newSubject)
  await tmplDialog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(tmplDialog).toBeHidden()
  await expect(page.getByText(newSubject)).toBeVisible()

  // 4. Ingest an inbound email using the generated webhook bearer token -> creates incident + reply adds comment.
  const origin = new URL((await page.request.get('/healthz')).url()).origin
  const anonCtx = await browser.newContext({ baseURL: origin, storageState: undefined })
  try {
    const createRes = await anonCtx.request.post('/api/servidora/1/email/inbound', {
      headers: {
        Authorization: `Bearer ${token}`,
        'Content-Type': 'message/rfc822',
      },
      data: `Authentication-Results: mx.example.com; dmarc=pass header.from=example.com\r\nFrom: Email Caller <${callerEmail}>\r\nMessage-ID: <e2e-create-${tag}@example.com>\r\nSubject: Printer jam ${tag}\r\n\r\nPaper jammed on floor 2.`,
    })
    expect(createRes.status()).toBe(201)
    const created = (await createRes.json()) as { action: string; recordId: string; number: string }
    expect(created.action).toBe('created_incident')
    expect(created.number).toMatch(/^INC/)

    const replyRes = await anonCtx.request.post('/api/servidora/1/email/inbound', {
      headers: {
        Authorization: `Bearer ${token}`,
        'Content-Type': 'message/rfc822',
      },
      data: `Authentication-Results: mx.example.com; dmarc=pass header.from=example.com\r\nFrom: Email Caller <${callerEmail}>\r\nMessage-ID: <e2e-reply-${tag}@example.com>\r\nSubject: Re: [${created.number}] Printer jam ${tag}\r\n\r\nStill blinking red.\r\n\r\nOn Mon someone wrote:\r\n> Old quote`,
    })
    expect(replyRes.status()).toBe(200)
    const replied = (await replyRes.json()) as { action: string; recordId: string }
    expect(replied.action).toBe('added_comment')
    expect(replied.recordId).toBe(created.recordId)

    // 5. Inspect Activity tab (both Inbound and Outbound logs) and check accessibility.
    await page.getByRole('tab', { name: 'Activity' }).click()
    await expect(page.getByText(`Printer jam ${tag}`).first()).toBeVisible()
    await checkPage(page)

    await page.getByRole('button', { name: 'Outbound', exact: true }).click()
    // This site has no mail server, so nothing waits to be sent.
    await expect(page.getByText('No email activity')).toBeVisible()
    await checkPage(page)

    // 6. Open the created incident and verify the emailed reply appears as a public comment.
    await open(page, `/records/incident?open=incident/${created.recordId}`)
    const recDialog = dialog(page)
    await expect(recDialog.locator('[data-journal-entry="public"]').filter({ hasText: 'Still blinking red.' })).toBeVisible()

    // 7. Non-administrator cannot access /api/servidora/1/email/settings.
    const signIn = await anonCtx.request.post('/api/servidora/1/session', { data: { email: callerEmail, password } })
    expect(signIn.status()).toBe(200)
    const forbidden = await anonCtx.request.get('/api/servidora/1/email/settings')
    expect(forbidden.status()).toBe(403)
  } finally {
    await anonCtx.close()
  }

  // 8. Verify dark theme and RTL Hebrew on /email pass axe-core, target-size, and alignment.
  await open(page, '/email', 'he', 'dark')
  await expect(page.getByRole('heading', { name: 'דוא״ל', exact: true })).toBeVisible()
  await checkPage(page)
})
