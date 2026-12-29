import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'

const dialog = (page: Page) => page.locator('dialog[open]').last()
const button = (page: Page, name: string | RegExp) => dialog(page).getByRole('button', { name, exact: true })
const unique = () => `${test.info().project.name}${Date.now()}`

test('an administrator builds a flow, triggers it, and inspects its run log', async ({ page }) => {
  const flowName = `Escalation ${unique()}`
  const marker = `FlowE2E-${unique()}`

  await open(page, '/flows')
  await checkPage(page)

  // Create a new flow via small modal.
  await page.getByRole('button', { name: 'Create' }).click()
  await dialog(page).getByLabel('Name').fill(flowName)
  await dialog(page).getByLabel('Table').fill('task')
  await dialog(page).getByRole('option', { name: /\(task\)/ }).first().click()
  await dialog(page).getByRole('button', { name: 'Set the condition' }).click()
  await dialog(page).getByLabel('Field').selectOption('Short description')
  await dialog(page).getByRole('combobox', { name: 'Condition' }).selectOption('starts with')
  await dialog(page).getByLabel('Value').fill(marker)
  await button(page, 'Apply').click()
  await checkPage(page)
  await button(page, 'Save').click()

  // Large flow builder modal opens with Steps and Runs tabs.
  await expect(dialog(page).getByRole('heading')).toContainText(flowName)
  await checkPage(page)

  // Add an update_record step.
  await button(page, 'Add a step').click()
  await dialog(page).getByLabel('Step name').fill('Stamp description')
  await dialog(page).getByLabel('Step type').selectOption('Update record')
  await dialog(page).getByLabel('Field').selectOption('Description')
  await dialog(page).getByLabel('Value').fill('Updated by E2E flow')
  await checkPage(page)
  await button(page, 'Save').click()

  // Add a wait duration step and save steps.
  await button(page, 'Add a step').click()
  await dialog(page).getByLabel('Step name').fill('Pause briefly')
  await dialog(page).getByLabel('Step type').selectOption('Wait')
  await dialog(page).getByLabel('Wait for').selectOption('For a duration')
  await dialog(page).getByLabel('Minutes to wait').fill('10')
  await button(page, 'Save').click()

  // Changing the settings meanwhile keeps the steps that aren't saved yet.
  await button(page, 'Edit settings').click()
  await dialog(page).getByLabel('Description').fill('Tells people')
  await button(page, 'Save').click()
  await expect(dialog(page).getByText('Tells people')).toBeVisible()
  await expect(dialog(page).getByText('Pause briefly')).toBeVisible()

  await button(page, 'Save steps').click()
  await expect(button(page, 'Save steps')).toBeDisabled()
  await checkPage(page)

  // Trigger the flow by creating a matching task record.
  const created = await page.request.post('/api/now/table/task', { data: { short_description: `${marker}: verify` } })
  expect(created.status()).toBe(201)
  const taskId = (await created.json()).result.sys_id as string
  const fetched = await (await page.request.get(`/api/now/table/task/${taskId}`)).json()
  expect(fetched.result.description).toBe('Updated by E2E flow')

  // Inspect execution runs and step audit log, then cancel the waiting run.
  await dialog(page).getByRole('tab', { name: 'Runs' }).click()
  await expect(dialog(page).getByRole('button', { name: 'Waiting' }).first()).toBeVisible()
  await checkPage(page)
  await dialog(page).getByRole('button', { name: 'Waiting' }).first().click()
  await expect(dialog(page).getByText('Stamp description')).toBeVisible()
  await expect(dialog(page).getByText('Pause briefly')).toBeVisible()
  await checkPage(page)
  await button(page, 'Cancel run').click()
  await expect(dialog(page).getByText('Cancelled').first()).toBeVisible()
  await page.keyboard.press('Escape')

  // Clean up the flow.
  await dialog(page).getByRole('tab', { name: 'Steps' }).click()
  await button(page, 'Delete').click()
  await button(page, 'Delete').click()
  await expect(page.locator('dialog[open]')).toHaveCount(0)
})

for (const [locale, theme] of [['de', 'dark'], ['he', 'light']] as const) {
  test(`flows in ${locale}, ${theme}`, async ({ page }) => {
    await open(page, '/flows', locale, theme)
    await checkPage(page)
  })
}
