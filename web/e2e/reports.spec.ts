import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'

const dialog = (page: Page) => page.locator('dialog[open]').last()

for (const [locale, theme] of [['en', 'light'], ['en', 'dark'], ['he', 'light'], ['he', 'dark']] as const) {
  test(`operations dashboard renders accessibly in ${locale}, ${theme}`, async ({ page }) => {
    await open(page, '/reports', locale, theme)
    await expect(page.locator('article').first()).toBeVisible()
    await checkPage(page)
  })
}

test('create a report with live preview, view breakdown, and export CSV', async ({ page }) => {
  const key = `${test.info().project.name}${Date.now()}`
  const origin = new URL((await page.goto('/reports'))!.url()).origin

  for (const impact of ['1', '3']) {
    const created = await page.request.post('/api/now/table/incident', {
      data: { short_description: `REP-${key}`, impact, urgency: impact },
      headers: { Origin: origin },
    })
    expect(created.status()).toBe(201)
  }

  await open(page, '/reports')
  await expect(page.getByRole('heading', { name: 'Open work', exact: true })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Targets met', exact: true })).toBeVisible()

  await page.getByRole('button', { name: 'New report' }).click()
  await dialog(page).getByLabel('Name').fill(`Incidents ${key}`)
  await dialog(page).getByLabel('Table').selectOption('incident')
  await dialog(page).getByLabel('Display').selectOption('bar')
  await dialog(page).getByLabel('Group by').selectOption('priority')
  await dialog(page).getByLabel('Filter').fill(`short_description=REP-${key}`)
  await dialog(page).getByRole('button', { name: 'Preview' }).click()
  await expect(dialog(page).getByText('Live preview')).toBeVisible()
  await expect(dialog(page).getByRole('link', { name: 'Critical' })).toBeVisible()
  await expect(dialog(page).getByRole('link', { name: 'Low' })).toBeVisible()
  await checkPage(page)
  // A preview of something else goes away.
  await dialog(page).getByLabel('Calculation').selectOption('percent')
  await expect(dialog(page).getByText('Live preview')).toHaveCount(0)
  await dialog(page).getByLabel('Calculation').selectOption('count')
  await dialog(page).getByRole('button', { name: 'Save' }).click()
  await expect(page.locator('dialog[open]')).toHaveCount(0)

  await page.getByRole('tab', { name: 'Saved reports' }).click()
  await expect(page.getByRole('button', { name: `Incidents ${key}` })).toBeVisible()
  await checkPage(page)
  await page.getByRole('button', { name: `Incidents ${key}` }).click()
  await expect(dialog(page).getByRole('heading', { name: `Incidents ${key}` })).toBeVisible()
  await expect(dialog(page).getByText('Breakdown')).toBeVisible()
  await checkPage(page)

  // Editing starts with what was saved, also the choices that depend on the table.
  await dialog(page).getByRole('button', { name: 'Edit' }).click()
  await expect(dialog(page).getByLabel('Group by')).toHaveValue('priority')
  await expect(dialog(page).getByLabel('Table')).toHaveValue('incident')
  await dialog(page).getByRole('button', { name: 'Cancel' }).click()
  await page.getByRole('button', { name: `Incidents ${key}` }).click()

  const csvHref = await dialog(page).getByRole('link', { name: 'Export CSV' }).getAttribute('href')
  expect(csvHref).toBeTruthy()
  const csvResp = await page.request.get(csvHref!)
  expect(csvResp.status()).toBe(200)
  expect(csvResp.headers()['content-type']).toContain('text/csv')
  const csvText = await csvResp.text()
  expect(csvText).toContain('Critical,1,50')
  expect(csvText).toContain('Low,1,50')
})

test('build a personal dashboard with a saved report widget', async ({ page }) => {
  const key = `${test.info().project.name}${Date.now()}`
  const origin = new URL((await page.goto('/reports'))!.url()).origin

  const created = await page.request.post('/api/now/table/incident', {
    data: { short_description: `DASH-${key}`, impact: '1', urgency: '1' },
    headers: { Origin: origin },
  })
  expect(created.status()).toBe(201)

  const rep = await page.request.post('/api/servidora/1/reports', {
    data: {
      name: `Widget ${key}`,
      table: 'incident',
      query: `short_description=DASH-${key}`,
      chartType: 'bar',
      aggregate: 'count',
      groupBy: 'priority',
      bucket: 'value',
      sort: 'value_desc',
      limit: 25,
      shared: false,
    },
    headers: { Origin: origin },
  })
  expect(rep.status()).toBe(201)

  await open(page, '/reports')
  await page.getByRole('button', { name: 'New dashboard' }).click()
  await dialog(page).getByLabel('Name').fill(`Desk ${key}`)
  await dialog(page).getByLabel('Add a report').selectOption({ label: `Widget ${key} (Incident)` })
  await dialog(page).getByRole('button', { name: 'Add', exact: true }).click()
  await dialog(page).getByLabel('Width').selectOption('2')
  await checkPage(page)
  await dialog(page).getByRole('button', { name: 'Save' }).click()
  await expect(page.locator('dialog[open]')).toHaveCount(0)

  const widget = page.locator('article').filter({ hasText: `Widget ${key}` })
  await expect(widget.getByRole('heading', { name: `Widget ${key}` })).toBeVisible()
  await expect(widget.getByRole('link', { name: 'Critical' })).toBeVisible()
  await checkPage(page)
})
