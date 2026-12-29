import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'

const dialog = (page: Page) => page.locator('dialog[open]').last()

test('administrators manage schedules and targets, and tasks show live progress', async ({ page }) => {
  const key = `${test.info().project.name}${Date.now()}`
  await open(page, '/slas')
  await checkPage(page)

  // Switch to Schedules tab and create a new schedule.
  await page.getByRole('tab', { name: 'Schedules' }).click()
  await checkPage(page)
  await page.getByRole('button', { name: 'New schedule' }).click()
  await dialog(page).getByLabel('Name').fill(`NY Desk ${key}`)
  await dialog(page).getByLabel('Time zone').fill('America/New_York')
  await dialog(page).getByRole('button', { name: 'Add holiday' }).click()
  await dialog(page).getByLabel('Date').fill('2026-12-25')
  await checkPage(page)
  await dialog(page).getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('cell', { name: `NY Desk ${key}` })).toBeVisible()

  // Switch back to Targets tab and create a target definition scoped to this test's incident.
  await page.getByRole('tab', { name: 'Targets' }).click()
  await page.getByRole('button', { name: 'New target' }).click()
  await dialog(page).getByLabel('Name').fill(`Response ${key}`)
  await dialog(page).getByLabel('Kind').selectOption('response')
  await dialog(page).getByLabel('Duration (minutes)').fill('60')
  await dialog(page).getByLabel('Schedule').selectOption({ label: `NY Desk ${key} (America/New_York)` })
  await dialog(page).getByLabel('Start when').fill(`short_description=SLA-${key}`)
  await dialog(page).getByLabel('Pause when').fill('state=3')
  await dialog(page).getByLabel('Stop when').fill('state!=1')
  await checkPage(page)
  await dialog(page).getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('cell', { name: `Response ${key}` })).toBeVisible()
  await checkPage(page)

  // Create a matching incident and open its Service levels tab.
  const origin = new URL(page.url()).origin
  const created = await page.request.post('/api/now/table/incident', {
    data: { short_description: `SLA-${key}`, impact: '1', urgency: '1' },
    headers: { Origin: origin },
  })
  expect(created.status()).toBe(201)
  const incId = (await created.json()).result.sys_id as string

  await open(page, `/records/incident?open=incident/${incId}&tab=slas`)
  await expect(dialog(page).getByRole('heading', { name: `Response ${key}` })).toBeVisible()
  await expect(dialog(page).getByText('In progress')).toBeVisible()
  await checkPage(page)

  // Move incident to In progress -> response target is achieved.
  const updated = await page.request.patch(`/api/now/table/incident/${incId}`, {
    data: { state: '2' },
    headers: { Origin: origin },
  })
  expect(updated.status()).toBe(200)
  await open(page, `/records/incident?open=incident/${incId}&tab=slas`)
  await expect(dialog(page).getByText('Achieved')).toBeVisible()
  await checkPage(page)
})
