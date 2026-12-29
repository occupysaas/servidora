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

    await expect(d.locator('[data-journal-mode="internal"]')).toBeVisible()
    await d.getByLabel('Work notes').fill('STAFF_ONLY_INTERNAL_NOTE')
    await button(page, 'Add work note').click()
    const noteCard = d.locator('[data-journal-entry="internal"]').filter({ hasText: 'STAFF_ONLY_INTERNAL_NOTE' })
    await expect(noteCard).toBeVisible()
    await expect(noteCard).toContainText('Staff only')

    await d.getByRole('button', { name: /Comments/ }).click()
    await expect(d.locator('[data-journal-mode="public"]')).toBeVisible()
    await d.getByLabel('Comments').fill('Hello, we are investigating your VPN issue.')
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

    // Requester posts a reply comment and attaches a file without record write access.
    await md.getByLabel('Comments').fill('Thanks, still dropping every 10 minutes.')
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
