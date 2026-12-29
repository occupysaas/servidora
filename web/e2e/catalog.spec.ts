import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'

const dialog = (page: Page) => page.locator('dialog[open]').last()
const button = (page: Page, name: string) => dialog(page).getByRole('button', { name, exact: true })
const unique = () => `${test.info().project.name} ${Date.now()}`

async function add(page: Page, table: string, data: Record<string, string>) {
  const reply = await page.request.post(`/api/now/table/${table}`, { data })
  expect(reply.status()).toBe(201)
  return (await reply.json()).result.sys_id as string
}

test('someone sets up what an item asks', async ({ page }) => {
  const name = `Laptop ${unique()}`
  const category = await add(page, 'sc_category', { name: `Hardware ${unique()}`, description: 'Things with a plug' })
  await add(page, 'sc_cat_item', { name, short_description: 'A computer to carry', category })
  await open(page, '/catalog')
  await page.getByLabel('Find something').fill(name)
  await expect(page.getByRole('main').getByRole('listitem')).toHaveCount(1)
  await checkPage(page)
  await page.getByRole('button', { name }).click()
  await expect(dialog(page).getByText('This item asks no questions.').first()).toBeVisible()

  await button(page, 'Change the questions').click()
  await button(page, 'Add a question').click()
  await button(page, 'Apply').click()
  await expect(dialog(page).getByText('Enter a value.')).toBeVisible()
  await dialog(page).getByLabel('Question').fill('Why do you need it?')
  await dialog(page).getByLabel('Longest text').fill('1000')
  await dialog(page).getByLabel('Needs an answer').check()
  await checkPage(page)
  await button(page, 'Apply').click()
  await button(page, 'Add a question').click()
  await dialog(page).getByLabel('Question').fill('Size')
  await dialog(page).getByLabel('Kind of answer').selectOption('Choice')
  await dialog(page).getByLabel('Label 1').fill('Small')
  await button(page, 'Apply').click()
  await button(page, 'Add a question').click()
  await dialog(page).getByLabel('Question').fill('Who agreed?')
  await dialog(page).getByLabel('Kind of answer').selectOption('Another record')
  await dialog(page).getByLabel('Points to records of').fill('sys_user')
  await dialog(page).getByRole('option', { name: '(sys_user)' }).click()
  await button(page, 'Apply').click()
  await button(page, 'Move up: Size').click()
  await expect(dialog(page).getByRole('listitem').first()).toContainText('Size')
  await checkPage(page)
  await button(page, 'Save').click()

  await expect(dialog(page).getByLabel('Why do you need it? (required)', { exact: true })).toBeVisible()
  await dialog(page).getByLabel('Size', { exact: true }).selectOption('Small')
  await dialog(page).getByLabel('Who agreed?', { exact: true }).fill('ada')
  await dialog(page).getByRole('option', { name: /ada/i }).first().click()
  await checkPage(page)
  await page.reload()
  await expect(dialog(page).getByLabel('Size', { exact: true })).toBeVisible()
  await page.goBack()

  await page.goto(`/catalog?category=${category}`)
  await expect(page.getByText('Things with a plug')).toBeVisible()
  await page.goto('/catalog?item=00000000000000000000000000000000')
  await expect(dialog(page).getByText('This item doesn\'t exist, or you can\'t see it.')).toBeVisible()
})

test('two people change questions at once', async ({ page }) => {
  const id = await add(page, 'sc_cat_item', { name: `Chair ${unique()}` })
  const path = `/api/servidora/1/catalog/${id}/questions`
  const ask = (label: string) => ({ name: label.toLowerCase(), label, type: 'text' })
  await page.request.put(path, { data: { questions: [ask('Colour')] } })
  await open(page, `/catalog?item=${id}`)
  await button(page, 'Change the questions').click()
  await button(page, 'Remove: Colour').click()
  await expect(button(page, 'Add a question')).toBeFocused()
  await page.request.put(path, { data: { questions: [ask('Colour'), ask('Height')] } })
  await button(page, 'Save').click()
  await expect(dialog(page).getByText('Someone else has changed the questions')).toBeVisible()
  await button(page, 'Save').click()
  await expect(dialog(page).getByText('Someone else has changed the questions')).toBeVisible()
  expect((await (await page.request.get(`/api/servidora/1/catalog/${id}`)).json()).questions).toHaveLength(2)
})

for (const [locale, theme] of [['de', 'dark'], ['he', 'light']] as const) {
  test(`catalog in ${locale}, ${theme}`, async ({ page }) => {
    const id = await add(page, 'sc_cat_item', { name: `Key ${unique()}`, description: 'Opens the door' })
    const types = ['text', 'number', 'date', 'date_time', 'yes_no'].map((type) => ({ name: type, label: type, type, hint: 'Help' }))
    await page.request.put(`/api/servidora/1/catalog/${id}/questions`, { data: { questions: types } })
    await open(page, '/catalog', locale, theme)
    await expect(page.getByRole('main').getByRole('listitem').first()).toBeVisible()
    await checkPage(page)
    await page.goto(`/catalog?item=${id}`)
    await expect(dialog(page).locator('form input').first()).toBeVisible()
    await checkPage(page)
    await dialog(page).locator('button').filter({ hasText: /./ }).first().click()
    await expect(dialog(page).locator('ol li')).toHaveCount(5)
    await checkPage(page)
  })
}
