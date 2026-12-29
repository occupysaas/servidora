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
const ask = (label: string, more: object = {}) => ({ name: label.toLowerCase(), label, type: 'text', ...more })
const put = (page: Page, id: string, what: string, data: object) => page.request.put(`/api/servidora/1/catalog/${id}/${what}`, { data })

test('someone asks for an item, and an agent works on it', async ({ page }) => {
  const group = `Buyers ${unique()}`
  await add(page, 'sys_user_group', { name: group })
  const id = await add(page, 'sc_cat_item', { name: `Laptop ${unique()}` })
  await put(page, id, 'questions', { questions: [ask('Reason', { mandatory: true }), ask('When', { type: 'date_time' })] })
  await open(page, `/catalog?item=${id}`)

  await button(page, 'Change the tasks').click()
  await button(page, 'Add a task').click()
  await dialog(page).getByLabel('What to do').fill('Order it')
  await dialog(page).getByLabel('Group').fill(group)
  await dialog(page).getByRole('option', { name: group }).click()
  await checkPage(page)
  await button(page, 'Apply').click()
  await button(page, 'Add a task').click()
  await dialog(page).getByLabel('What to do').fill('Hand it over')
  await button(page, 'Apply').click()
  await expect(dialog(page).getByRole('listitem').first()).toContainText(group)
  await checkPage(page)
  await button(page, 'Save').click()

  await button(page, 'Request').click()
  await expect(dialog(page).getByText('Enter a value.')).toBeVisible()
  await dialog(page).getByLabel('Reason (required)', { exact: true }).fill('Mine broke')
  await button(page, 'Request').click()
  await expect(page).toHaveURL(/\/requests\?open=/)
  await expect(dialog(page).getByText('Mine broke')).toBeVisible()
  await expect(dialog(page).getByText('Later')).toBeVisible()
  await checkPage(page)

  await button(page, 'Order it').click()
  await expect(page).toHaveURL(/\/records\/sc_task\?open=/)
  await expect(dialog(page).getByText('Mine broke')).toBeVisible()
  await checkPage(page)
  await button(page, 'Edit').click()
  await dialog(page).getByLabel('State', { exact: true }).selectOption('Done')
  await button(page, 'Save').click()
  await expect(dialog(page).getByText('Later')).toHaveCount(0)
  await expect(button(page, 'Hand it over')).toBeVisible()
})

test('someone collects items for another person', async ({ page }) => {
  const key = await add(page, 'sc_cat_item', { name: `Key ${unique()}` })
  const chair = await add(page, 'sc_cat_item', { name: `Chair ${unique()}` })
  await put(page, chair, 'questions', { questions: [ask('Colour')] })
  await open(page, `/catalog?item=${key}`)
  await button(page, 'Add to the basket').click()
  await page.goto(`/catalog?item=${chair}`)
  await dialog(page).getByLabel('Colour').fill('Red')
  await button(page, 'Add to the basket').click()
  await page.getByRole('button', { name: 'Basket (2)' }).click()
  await expect(dialog(page).getByRole('listitem')).toHaveCount(2)
  await checkPage(page)

  // Meanwhile the questions change.
  await put(page, chair, 'questions', { questions: [ask('Height')] })
  await button(page, 'Request').click()
  await expect(dialog(page).getByText('The questions of this item have changed. Open it again.')).toBeVisible()
  await dialog(page).getByRole('button', { name: /^Change: Chair/ }).click()
  await dialog(page).getByLabel('Height').fill('High')
  await button(page, 'Save').click()
  await expect(dialog(page).getByRole('listitem')).toHaveCount(2)
  await dialog(page).getByRole('button', { name: /^Remove: Chair/ }).click()
  await expect(dialog(page).getByRole('button', { name: /^Remove: Key/ })).toBeFocused()
  await button(page, 'Request').click()
  await expect(page).toHaveURL(/\/requests\?open=/)
  await expect(dialog(page).getByRole('heading', { name: /Key/ }).first()).toBeVisible()
  await page.goto('/catalog')
  await expect(page.getByRole('main').getByRole('listitem').first()).toBeVisible()
  await expect(page.getByRole('button', { name: /^Basket/ })).toHaveCount(0)
})

for (const [locale, theme] of [['de', 'dark'], ['he', 'light']] as const) {
  test(`requests in ${locale}, ${theme}`, async ({ page }) => {
    const id = await add(page, 'sc_cat_item', { name: `Desk ${unique()}` })
    await put(page, id, 'questions', { questions: [ask('When', { type: 'date_time' }), ask('Count', { type: 'number', decimals: 1 })] })
    await put(page, id, 'steps', { steps: [{ shortDescription: 'Build it' }, { shortDescription: 'Clean up' }] })
    const reply = await page.request.post('/api/servidora/1/requests', { data: { items: [{ item: id, answers: { when: '2026-12-31 13:45:00', count: '2.5' } }] } })
    expect(reply.status()).toBe(201)
    await open(page, '/requests', locale, theme)
    await expect(page.getByRole('main').getByRole('listitem').first()).toBeVisible()
    await checkPage(page)
    await page.goto(`/requests?open=${(await reply.json()).id}`)
    await expect(dialog(page).getByText('Clean up')).toBeVisible()
    await checkPage(page)
  })
}
