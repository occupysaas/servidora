import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'

const dialog = (page: Page) => page.locator('dialog[open]').last()
const button = (page: Page, name: string | RegExp) => dialog(page).getByRole('button', { name, exact: true })
const unique = () => `${test.info().project.name}${Date.now()}`
const path = '/api/servidora/1/tables'

test('an administrator makes a table, its form and its access', async ({ page }) => {
  const label = `Gerät ${unique()}`
  const name = label.toLowerCase().replace('ä', 'a').replaceAll(' ', '_')
  await open(page, '/tables')
  await checkPage(page)
  await page.getByRole('button', { name: 'Create' }).click()
  await button(page, 'Save').click()
  await expect(dialog(page).getByText('Enter a value.')).toHaveCount(2)
  await dialog(page).getByLabel('Label').fill(label)
  await expect(dialog(page).getByLabel('Name for programs')).toHaveValue(name)
  await dialog(page).getByLabel('Number prefix').fill('dev')
  await checkPage(page)
  await button(page, 'Save').click()

  // Fields.
  await expect(dialog(page).getByRole('heading')).toContainText(label)
  await button(page, 'Add a field').click()
  await dialog(page).getByLabel('Label', { exact: true }).fill('Size')
  await dialog(page).getByLabel('Type').selectOption('Choice')
  await dialog(page).getByLabel('Label 1').fill('Small')
  await expect(dialog(page).getByLabel('Value 1')).toHaveValue('small')
  await button(page, 'Add a choice').click()
  await dialog(page).getByLabel('Label 2').fill('Large')
  await button(page, 'Move up: Large').click()
  await expect(dialog(page).getByLabel('Label 1')).toHaveValue('Large')
  await checkPage(page)
  await button(page, 'Save').click()
  await button(page, 'Add a field').click()
  await dialog(page).getByLabel('Label', { exact: true }).fill('Owner')
  await dialog(page).getByLabel('Type').selectOption('Another record')
  await dialog(page).getByLabel('Points to records of').fill('sys_user')
  await dialog(page).getByRole('option', { name: '(sys_user)' }).click()
  await button(page, 'Save').click()
  await expect(dialog(page).getByRole('cell', { name: 'Another record: sys_user' })).toBeVisible()
  await button(page, 'Size').click()
  await dialog(page).getByLabel('Needs a value').check()
  await button(page, 'Save').click()
  await expect(dialog(page).getByRole('row', { name: /Size/ })).toContainText('Needs a value')
  await checkPage(page)

  // The form.
  await dialog(page).getByRole('tab', { name: 'Form' }).click()
  await checkPage(page)
  await button(page, 'Arrange the form').click()
  await button(page, 'Add a section').click()
  await dialog(page).getByLabel('Heading of section 2').fill('People')
  await button(page, 'Move down: Owner').click()
  await expect(button(page, 'Move up: Owner')).toBeFocused()
  await button(page, 'Take off the form: Number').click()
  await expect(button(page, 'Take off the form: Owner')).toBeFocused()
  await checkPage(page)
  await button(page, 'Save').click()
  await expect(dialog(page).getByRole('heading', { name: 'People' })).toBeVisible()
  await expect(dialog(page).getByRole('tabpanel', { name: 'Form' }).getByText('Number', { exact: true })).toHaveCount(0)

  // Access.
  await dialog(page).getByRole('tab', { name: 'Access' }).click()
  await button(page, 'Give access').click()
  await button(page, 'Save').click()
  await expect(dialog(page).getByText('Enter a value.')).toBeVisible()
  await dialog(page).getByLabel('Role').fill('agen')
  await dialog(page).getByRole('option', { name: 'agent' }).click()
  await button(page, 'Set the condition').click()
  await dialog(page).getByLabel('Field').selectOption('Owner')
  await dialog(page).getByRole('combobox', { name: 'Condition' }).selectOption('is me')
  await button(page, 'Apply').click()
  await expect(dialog(page).getByText('Owner is me')).toBeVisible()
  await checkPage(page)
  await button(page, 'Save').click()
  await expect(dialog(page).getByRole('row', { name: /agent/ })).toContainText('Owner is me')
  await checkPage(page)

  // What people get.
  await page.goto(`/records/${name}`)
  await page.getByRole('button', { name: 'Create' }).click()
  await expect(dialog(page).getByRole('group', { name: 'People' }).getByLabel('Owner')).toBeVisible()
  await expect(dialog(page).getByLabel('Number')).toHaveCount(0)
  await dialog(page).getByLabel('Name').fill('Lamp')
  await dialog(page).getByLabel('Size').selectOption('Large')
  await checkPage(page)
  await button(page, 'Save').click()
  await expect(dialog(page).getByRole('heading', { name: 'People' })).toBeVisible()
  await checkPage(page)

  // Take the access away again.
  await page.goto(`/tables?open=${name}&tab=access`)
  await dialog(page).getByRole('button', { name: /^Remove:/ }).click()
  await button(page, 'Delete').click()
  await expect(dialog(page).getByText('Only administrators have access')).toBeVisible()
})

test('hidden fields keep their place and leave the lists', async ({ page }) => {
  const name = `hide_${unique()}`
  const text = (field: string) => ({ name: field.toLowerCase(), label: field, type: 'text' })
  await page.request.post(path, { data: { name, label: name, fields: ['Name', 'Secret', 'Other'].map(text) } })
  await page.request.put(`${path}/${name}/form`, { data: { sections: [{ label: 'First', fields: ['secret', 'name'] }, { label: 'Second', fields: ['other'] }] } })
  await page.request.patch(`${path}/${name}/fields/secret`, { data: { hidden: true } })
  await page.request.post(`/api/now/table/${name}`, { data: { name: 'One', secret: 'Hush' } })
  await open(page, `/records/${name}?columns=name,secret`)
  await expect(page.getByRole('button', { name: 'One' })).toBeVisible()
  await expect(page.getByText('Hush')).toHaveCount(0)
  await page.goto(`/tables?open=${name}&tab=form`)
  await button(page, 'Arrange the form').click()
  await expect(dialog(page).getByText('Secret (Hidden)')).toBeVisible()
  await dialog(page).getByLabel('Heading of section 2').fill('Last')
  await button(page, 'Save').click()
  await expect(dialog(page).getByRole('heading', { name: 'Last' })).toBeVisible()
  expect((await (await page.request.get(`${path}/${name}`)).json()).form.sections[0].fields).toEqual(['secret', 'name'])
})

test('two administrators change access at once', async ({ page }) => {
  const name = `rules_${unique()}`
  await page.request.post(path, { data: { name, label: name, fields: [] } })
  await open(page, `/tables?open=${name}&tab=access`)
  await button(page, 'Give access').click()
  await dialog(page).getByLabel('Who').selectOption('Everyone signed in')
  await page.request.put(`${path}/${name}/rules`, { data: { rules: [{ action: 'create' }] } })
  await button(page, 'Save').click()
  await expect(dialog(page).getByText('Someone else has changed the rules')).toBeVisible()
  await button(page, 'Save').click()
  await expect(dialog(page).getByRole('row')).toHaveCount(3)
})

test('an administrator undoes mistakes', async ({ page }) => {
  const name = `undo_${unique()}`
  await page.request.post(path, { data: { name, label: 'Before', fields: [{ name: 'name', label: 'Name', type: 'text' }] } })
  await page.request.patch(`${path}/${name}`, { data: { label: 'Mistake' } })
  await page.request.put(`${path}/${name}/rules`, { data: { rules: [{ action: 'read' }] } })
  await open(page, '/log')
  const undo = async (what: string) => {
    await page.getByRole('row').filter({ hasText: name }).filter({ hasText: what }).first().getByRole('button').click()
    await button(page, 'Undo').click()
    await checkPage(page)
    await button(page, 'Undo').click()
    await expect(page.locator('dialog[open]')).toHaveCount(0)
  }
  await undo('Access rules changed')
  expect(await (await page.request.get(`${path}/${name}/rules`)).json()).toEqual({ rules: [] })
  await undo('Table changed')
  expect(await (await page.request.get(`${path}/${name}`)).json()).toMatchObject({ label: 'Before' })
  await undo('Table created')
  expect(await (await page.request.get(`${path}/${name}`)).json()).toMatchObject({ hidden: true })
  await page.goto('/tables')
  await page.getByLabel('Find a table').fill(name)
  await expect(page.getByRole('row').filter({ hasText: name })).toContainText('Hidden')
})

for (const [locale, theme] of [['de', 'dark'], ['he', 'light']] as const) {
  test(`tables in ${locale}, ${theme}`, async ({ page }) => {
    await open(page, '/tables?open=task', locale, theme)
    for (let i = 0; i < 3; i++) {
      await dialog(page).getByRole('tab').nth(i).click()
      await checkPage(page)
      await dialog(page).getByRole('tabpanel').locator('button').first().click()
      await expect(dialog(page).locator('form input, form select').first()).toBeVisible()
      await checkPage(page)
      await page.keyboard.press('Escape')
    }
  })
}
