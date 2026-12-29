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

  // Open the offline draft outline from the resolved incident.
  await dialog(page).getByRole('button', { name: 'Draft article outline' }).click()
  await expect(dialog(page).getByText(`# VPN outage ${key}`)).toBeVisible()
  await expect(dialog(page).getByText('Updated gateway keepalive interval to 30 seconds.')).toBeVisible()
  await checkPage(page)
  await dialog(page).getByRole('button', { name: 'Close' }).last().click()

  // Unlink the article and confirm it disappears.
  await dialog(page).getByRole('button', { name: `Unlink: VPN runbook ${key}` }).click()
  await expect(dialog(page).getByRole('link', { name: `VPN runbook ${key}` })).toHaveCount(0)
})
