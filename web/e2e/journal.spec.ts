import { execFileSync } from 'node:child_process'
import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'
import { password } from './setup'

const dialog = (page: Page) => page.locator('dialog[open]').last()
const button = (page: Page, name: string) => dialog(page).getByRole('button', { name, exact: true })
const unique = () => `${test.info().project.name}-${Date.now()}-${Math.floor(Math.random() * 10000)}`

test('staff distinguish work notes from comments, attach files, and notes never reach a requester', async ({ page, browser }) => {
  const tag = unique()
  const requesterEmail = `mei-${tag}@example.com`
  execFileSync('../servidora', ['add-user', '-email', requesterEmail, '-name', 'Mei Requester'], { input: password })

  const origin = new URL((await page.request.get('/healthz')).url()).origin
  const reqCtx = await browser.newContext({ baseURL: origin, storageState: undefined })
  try {
    // Sign in as the ordinary requester and open an incident.
    const signIn = await reqCtx.request.post('/api/servidora/1/session', { data: { email: requesterEmail, password } })
    expect(signIn.status()).toBe(200)
    const created = await reqCtx.request.post('/api/now/table/incident', { data: { short_description: `VPN ${tag}` } })
    expect(created.status()).toBe(201)
    const { sys_id: incId } = (await created.json()).result as { sys_id: string }

    // Staff opens the incident, posts an internal work note and a customer-visible comment,
    // and attaches both a public file and a staff-only file.
    await open(page, `/records/incident?open=incident/${incId}`)
    const d = dialog(page)

    const composer = d.locator('[data-journal-mode]')
    await expect(composer).toHaveAttribute('data-journal-mode', 'internal')
    await composer.getByLabel('Work notes').fill('STAFF_ONLY_INTERNAL_NOTE')
    await button(page, 'Add work note').click()
    const noteCard = d.locator('[data-journal-entry="internal"]').filter({ hasText: 'STAFF_ONLY_INTERNAL_NOTE' })
    await expect(noteCard).toBeVisible()
    await expect(noteCard).toContainText('Staff only')

    // A note that isn't posted yet never turns into a comment, and it stays.
    await composer.getByLabel('Work notes').fill('NOT_FOR_REQUESTERS')
    await composer.getByRole('button', { name: /Comments/ }).click()
    await expect(composer).toHaveAttribute('data-journal-mode', 'public')
    await expect(composer.getByLabel('Comments')).toHaveValue('')
    await composer.getByRole('button', { name: /Work notes/ }).click()
    await expect(composer.getByLabel('Work notes')).toHaveValue('NOT_FOR_REQUESTERS')
    const [note, comment] = [composer, d.locator('[data-journal-entry="internal"]').first()].map((part) => part.evaluate((el) => getComputedStyle(el).borderTopStyle))
    expect([await note, await comment]).toEqual(['dashed', 'dashed'])
    await composer.getByLabel('Work notes').fill('')
    await composer.getByRole('button', { name: /Comments/ }).click()
    await composer.evaluate((el) => getComputedStyle(el).borderTopStyle).then((style) => expect(style).toBe('solid'))
    await composer.getByLabel('Comments').fill('Hello, we are investigating your VPN issue.')
    await button(page, 'Post comment').click()
    const commentCard = d.locator('[data-journal-entry="public"]').filter({ hasText: 'Hello, we are investigating your VPN issue.' })
    await expect(commentCard).toBeVisible()
    await expect(commentCard).toContainText('Visible to requester')

    await d.getByLabel('Attach a file').setInputFiles({
      name: 'steps.txt',
      mimeType: 'text/plain',
      buffer: Buffer.from('Reconnect your VPN client.\n'),
    })
    await button(page, 'Attach file').click()
    await expect(d.locator('[data-file-entry="public"]').filter({ hasText: 'steps.txt' })).toBeVisible()

    await d.getByLabel('Attach a file').setInputFiles({
      name: 'secret-diag.txt',
      mimeType: 'text/plain',
      buffer: Buffer.from('SECRET_ROUTER_CONFIG\n'),
    })
    await d.getByLabel('Staff only').check()
    await button(page, 'Attach file').click()
    await expect(d.locator('[data-file-entry="internal"]').filter({ hasText: 'secret-diag.txt' })).toBeVisible()

    await checkPage(page)

    // Requester opens the same incident: sees ONLY the comment and public file, NEVER the note or internal file.
    const meiPage = await reqCtx.newPage()
    await open(meiPage, `/records/incident?open=incident/${incId}`)
    const md = dialog(meiPage)
    await expect(md.getByText('Hello, we are investigating your VPN issue.')).toBeVisible()
    await expect(md.getByText('steps.txt')).toBeVisible()
    await expect(md.getByText('STAFF_ONLY_INTERNAL_NOTE')).toHaveCount(0)
    await expect(md.getByText('secret-diag.txt')).toHaveCount(0)
    await expect(md.getByText('Staff only')).toHaveCount(0)

    const download = meiPage.waitForEvent('download')
    await md.locator('[data-file-entry="public"]').filter({ hasText: 'steps.txt' }).getByRole('link', { name: 'Download' }).click()
    expect((await download).suggestedFilename()).toBe('steps.txt')

    // Requester posts a reply comment and attaches a file without record write access.
    await md.locator('[data-journal-mode="public"]').getByLabel('Comments').fill('Thanks, still dropping every 10 minutes.')
    await button(meiPage, 'Post comment').click()
    await expect(md.getByText('Thanks, still dropping every 10 minutes.')).toBeVisible()

    await md.getByLabel('Attach a file').setInputFiles({
      name: 'client-log.txt',
      mimeType: 'text/plain',
      buffer: Buffer.from('client vpn disconnect log\n'),
    })
    await button(meiPage, 'Attach file').click()
    const meiFile = md.locator('[data-file-entry="public"]').filter({ hasText: 'client-log.txt' })
    await expect(meiFile).toBeVisible()
    await checkPage(meiPage)

    // Requester can delete their own uploaded file, but not the agent's file.
    await expect(md.locator('[data-file-entry="public"]').filter({ hasText: 'steps.txt' }).getByRole('button', { name: 'Delete' })).toHaveCount(0)
    await meiFile.getByRole('button', { name: 'Delete', exact: true }).click()
    await expect(dialog(meiPage).getByText('Delete this file?')).toBeVisible()
    await button(meiPage, 'Delete').click()
    await expect(md.locator('[data-file-entry="public"]').filter({ hasText: 'client-log.txt' })).toHaveCount(0)
  } finally {
    await reqCtx.close()
  }
})

test('the list of comments starts again with another filter', async ({ page }) => {
  const created = await page.request.post('/api/now/table/incident', { data: { short_description: `Long ${unique()}` } })
  const { sys_id: id } = (await created.json()).result as { sys_id: string }
  for (let i = 1; i <= 52; i++) {
    const reply = await page.request.post(`/api/servidora/1/records/incident/${id}/journal`, { data: { field: i % 26 ? 'work_notes' : 'comments', body: `Entry ${i}.` } })
    expect(reply.status()).toBe(201)
  }
  await open(page, `/records/incident?open=incident/${id}`)
  await expect(dialog(page).getByText('Entry 52.')).toBeVisible()
  await button(page, 'Older').click()
  await expect(dialog(page).getByText('Entry 1.')).toBeVisible()
  await dialog(page).getByRole('group', { name: 'Filter activity' }).getByRole('button', { name: 'Comments' }).click()
  await expect(dialog(page).getByText('Entry 52.')).toBeVisible()
  await expect(button(page, 'Newer')).toHaveCount(0)

  // An unsent comment outlives a change of the record, and closing asks first.
  const composer = dialog(page).locator('[data-journal-mode]')
  await composer.getByLabel('Work notes').fill('Half a thought')
  await button(page, 'Edit').click()
  await dialog(page).getByLabel('Short description').fill('Longer')
  await button(page, 'Save').click()
  await expect(composer.getByLabel('Work notes')).toHaveValue('Half a thought')
  await page.keyboard.press('Escape')
  await expect(composer).toBeVisible()
})

for (const [locale, theme] of [['en', 'dark'], ['he', 'light']] as const) {
  test(`comments, work notes and files in ${locale}, ${theme}`, async ({ page }) => {
    const created = await page.request.post('/api/now/table/incident', { data: { short_description: `Look ${unique()}` } })
    expect(created.status()).toBe(201)
    const { sys_id: incId } = (await created.json()).result as { sys_id: string }
    expect((await page.request.post(`/api/servidora/1/records/incident/${incId}/journal`, {
      data: { field: 'work_notes', body: 'Internal triage note' },
    })).status()).toBe(201)
    expect((await page.request.post(`/api/servidora/1/records/incident/${incId}/journal`, {
      data: { field: 'comments', body: 'Customer visible update' },
    })).status()).toBe(201)
    expect((await page.request.post(`/api/servidora/1/records/incident/${incId}/files`, {
      multipart: {
        file: { name: 'trace.txt', mimeType: 'text/plain', buffer: Buffer.from('trace\n') },
      },
    })).status()).toBe(201)

    await open(page, `/records/incident?open=incident/${incId}`, locale, theme)
    const d = dialog(page)
    await expect(d.locator('[data-journal-entry="internal"]')).toBeVisible()
    await expect(d.locator('[data-journal-entry="public"]')).toBeVisible()
    await expect(d.locator('[data-file-entry="public"]')).toBeVisible()
    await checkPage(page)
  })
}
