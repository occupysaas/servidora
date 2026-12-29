import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'

const dialog = (page: Page) => page.locator('dialog[open]').last()

test('incident articles tab links, unlinks, and drafts an outline from a resolved incident', async ({ page }) => {
  const key = `${test.info().project.name}${Date.now()}`
  await open(page, '/')

  const createReply = await page.request.post('/api/now/table/incident', {
    data: {
      short_description: `VPN outage ${key}`,
      description: 'Users lose connectivity after idle timeout.',
      state: '6',
      close_code: 'solved_permanently',
      close_notes: 'Updated gateway keepalive interval to 30 seconds.',
    },
    headers: { Origin: new URL(page.url()).origin },
  })
  expect(createReply.status()).toBe(201)
  const incId = (await createReply.json()).result.sys_id as string

  await open(page, `/records/incident?open=incident/${incId}&tab=articles`)
  await expect(dialog(page).getByRole('heading', { name: 'Linked articles' })).toBeVisible()
  await checkPage(page)

  // Link an article by URL and verify it appears.
  await dialog(page).getByRole('button', { name: 'Link by URL' }).click()
  await dialog(page).getByLabel('Article title').fill(`VPN runbook ${key}`)
  await dialog(page).getByLabel('URL').fill(`https://wiki.example.com/pages/${key}`)
  await dialog(page).getByRole('button', { name: 'Link', exact: true }).click()
  await expect(dialog(page).getByRole('link', { name: `VPN runbook ${key}` })).toBeVisible()
  await checkPage(page)
  await page.reload()
  await expect(dialog(page).getByRole('link', { name: `VPN runbook ${key}` })).toBeVisible()

  // Open the offline draft outline from the resolved incident.
  await dialog(page).getByRole('button', { name: 'Draft article outline' }).click()
  await expect(dialog(page).getByText(`# VPN outage ${key}`)).toBeVisible()
  await expect(dialog(page).getByText('Updated gateway keepalive interval to 30 seconds.')).toBeVisible()
  await checkPage(page)
  await dialog(page).getByRole('button', { name: 'Close' }).last().click()

  // Unlink the article and confirm it disappears.
  await dialog(page).getByRole('button', { name: `Unlink: VPN runbook ${key}` }).click()
  await expect(dialog(page).getByRole('link', { name: `VPN runbook ${key}` })).toHaveCount(0)
  await page.reload()
  await expect(dialog(page).getByText('No articles linked yet')).toBeVisible()
})

test('with Sophidora, pages are suggested and an article can be started', async ({ page }) => {
  await open(page, '/')
  const created = await page.request.post('/api/now/table/incident', {
    data: { short_description: `Printer ${Date.now()}`, state: '6', close_code: 'solved_permanently', close_notes: 'New toner.' },
    headers: { Origin: new URL(page.url()).origin },
  })
  const id = (await created.json()).result.sys_id as string
  const at = `**/api/servidora/1/incidents/${id}/articles`
  const found = { pageId: '7', title: 'Toner', spaceId: '1', spaceName: 'Help', excerpt: 'How to change it', url: 'https://wiki.example.com/pages/7' }
  await page.route(at, (route) => route.fulfill({ json: { configured: true, canWrite: true, resolved: true, articles: [] } }))
  let first = true
  await page.route(`${at}/suggestions*`, async (route) => {
    // The first search is still open when the next one starts.
    if (first) {
      first = false
      return
    }
    await route.fulfill({ json: { configured: true, query: 'toner', suggestions: [found] } })
  })
  await page.route('**/api/servidora/1/sophidora/spaces', (route) => route.fulfill({ json: { spaces: [{ id: '1', key: 'HELP', name: 'Help' }], defaultSpaceId: '1' } }))
  let sent: Record<string, string> = {}
  await page.route(`${at}/create`, async (route) => {
    sent = route.request().postDataJSON()
    await route.fulfill({ status: 201, json: { id: 'a', ...found, title: sent.title, createdFromIncident: true, linkedBy: 'Ada', linkedAt: new Date().toISOString() } })
  })
  await open(page, `/records/incident?open=incident/${id}&tab=articles`)
  await dialog(page).getByLabel('Search Sophidora pages').fill('toner')
  await dialog(page).getByRole('button', { name: 'Search', exact: true }).click()
  await expect(dialog(page).getByRole('link', { name: 'Toner' })).toBeVisible()
  await checkPage(page)

  // Changes aren't lost by accident, and what is emptied is sent empty.
  await dialog(page).getByRole('button', { name: 'Start an article' }).click()
  await dialog(page).getByLabel('Resolution').fill('')
  await checkPage(page)
  await page.keyboard.press('Escape')
  await dialog(page).locator('[data-keep]').click()
  await dialog(page).getByLabel('Article title').fill('Printer is empty')
  await dialog(page).getByRole('button', { name: 'Create in Sophidora' }).click()
  await expect(dialog(page).getByRole('link', { name: 'Printer is empty' })).toBeVisible()
  expect(sent.resolution).toBe('')
})
