import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'

const dialog = (page: Page) => page.locator('dialog[open]').last()
const button = (page: Page, name: string | RegExp) => dialog(page).getByRole('button', { name, exact: true })
const unique = () => `${test.info().project.name}-${Date.now()}`

async function add(page: Page, table: string, data: Record<string, string>) {
  const reply = await page.request.post(`/api/now/table/${table}`, { data, headers: { Origin: new URL(page.url()).origin } })
  expect(reply.status()).toBe(201)
  return (await reply.json()).result as { sys_id: string; number: string }
}

test('a problem links incidents and changes, shares a workaround, and resolves waiting incidents', async ({ page }) => {
  const key = unique()
  await open(page, '/')
  const problem = await add(page, 'problem', {
    short_description: `VPN rekey failure ${key}`,
    cause_notes: 'IKE timeout mismatch',
    workaround: 'Reconnect VPN client',
  })
  const unknown = await add(page, 'problem', { short_description: `Not understood ${key}` })
  const awaitingInc = await add(page, 'incident', {
    short_description: `Waiting incident ${key}`,
    state: '3',
    hold_reason: 'awaiting_problem',
    problem_id: problem.sys_id,
  })
  const activeInc = await add(page, 'incident', {
    short_description: `Active incident ${key}`,
    state: '2',
    problem_id: problem.sys_id,
  })
  const fixChange = await add(page, 'change_request', {
    short_description: `Gateway config update ${key}`,
    problem_id: problem.sys_id,
  })

  await open(page, `/records/problem?open=problem/${problem.sys_id}`)
  await expect(dialog(page).getByRole('heading').first()).toContainText(problem.number)
  await expect(dialog(page).getByText('Awaiting problem')).toBeVisible()
  await expect(dialog(page).getByRole('button', { name: new RegExp(awaitingInc.number) })).toBeVisible()
  await expect(dialog(page).getByRole('button', { name: new RegExp(activeInc.number) })).toBeVisible()
  await expect(dialog(page).getByRole('button', { name: new RegExp(fixChange.number) })).toBeVisible()
  await checkPage(page)

  // Mark as known error and verify it appears in the Known errors saved list.
  await button(page, 'Mark as known error').click()
  await expect(button(page, 'Remove known error')).toBeVisible()

  // Share workaround to open linked incidents.
  await button(page, 'Share workaround').click()
  await expect(dialog(page).getByText('2 open linked incidents')).toBeVisible()
  await checkPage(page)
  await button(page, 'Share workaround').click()
  await expect(dialog(page).getByText('Workaround shared with 2 open incidents.')).toBeVisible()

  // Move to Assess, then resolve with fix notes.
  await button(page, 'Go on to: Assess').click()
  await button(page, 'Resolve problem').click()
  await expect(dialog(page).getByText(/1 awaiting this problem will be resolved/)).toBeVisible()
  await dialog(page).getByLabel('Resolution code').selectOption('Duplicate')
  await expect(dialog(page).getByText(/None of them is resolved/)).toBeVisible()
  await dialog(page).getByLabel('Resolution code').selectOption('Fix applied')
  // What someone else writes meanwhile stays.
  const patched = await page.request.patch(`/api/now/table/problem/${problem.sys_id}`, { data: { cause_notes: 'Written meanwhile' } })
  expect(patched.status()).toBe(200)
  await dialog(page).getByLabel('Fix notes').fill('Aligned gateway IKE interval to 8h')
  await checkPage(page)
  await button(page, 'Resolve problem').click()
  await expect(dialog(page).getByText('Aligned gateway IKE interval to 8h')).toBeVisible()

  await expect(dialog(page).getByText('Written meanwhile')).toBeVisible()

  // Verify the awaiting incident moved to Resolved and the active incident stayed In progress.
  const awaitingAfter = await (await page.request.get(`/api/now/table/incident/${awaitingInc.sys_id}?sysparm_display_value=all`)).json()
  expect(awaitingAfter.result.state.value).toBe('6')
  expect(awaitingAfter.result.comments.display_value).toContain('Aligned gateway IKE interval to 8h')
  const activeAfter = await (await page.request.get(`/api/now/table/incident/${activeInc.sys_id}?sysparm_display_value=all`)).json()
  expect(activeAfter.result.state.value).toBe('2')
  expect(activeAfter.result.work_notes.display_value).toContain('Aligned gateway IKE interval to 8h')

  // Close the dialog and select the Known errors saved list.
  await button(page, 'Close').click()
  await page.getByLabel('List', { exact: true }).selectOption({ label: 'Known errors' })
  await expect(page.getByRole('button', { name: problem.number })).toBeVisible()
  await expect(page.getByRole('button', { name: unknown.number })).toHaveCount(0)
})

for (const [locale, theme] of [['de', 'dark'], ['he', 'light']] as const) {
  test(`problems in ${locale}, ${theme}`, async ({ page }) => {
    await open(page, '/', locale, theme)
    const prb = await add(page, 'problem', { short_description: `Locale ${unique()}`, known_error: 'true', workaround: 'Restart service' })
    await open(page, `/records/problem?open=problem/${prb.sys_id}`, locale, theme)
    await expect(dialog(page).getByRole('heading').first()).toContainText(prb.number)
    await checkPage(page)
  })
}
