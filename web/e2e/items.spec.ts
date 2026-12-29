import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'

const dialog = (page: Page) => page.locator('dialog[open]').last()

test('the map shows what depends on what', async ({ page }) => {
  const key = `${test.info().project.name}${Date.now()}`
  await open(page, '/')
  const add = async (table: string, data: Record<string, string>) => {
    const reply = await page.request.post(`/api/now/table/${table}`, { data, headers: { Origin: new URL(page.url()).origin } })
    expect(reply.status()).toBe(201)
    return (await reply.json()).result.sys_id as string
  }
  const portal = await add('cmdb_ci_service', { name: `Portal ${key}` })
  const app = await add('cmdb_ci_appl', { name: `Billing ${key}` })
  const server = await add('cmdb_ci_server', { name: `Server ${key}` })
  const { result } = await (await page.request.get('/api/now/table/cmdb_rel_type?sysparm_query=nameSTARTSWITHDepends')).json()
  await add('cmdb_rel_ci', { parent: portal, child: app, type: result[0].sys_id })

  await open(page, `/records/cmdb_ci?open=cmdb_ci_appl/${app}&tab=map`)
  await expect(dialog(page).getByRole('button', { name: `Portal ${key}` })).toBeVisible()
  await checkPage(page)

  await dialog(page).getByRole('button', { name: 'Add what it depends on' }).click()
  await expect(dialog(page).getByRole('heading', { name: /Relationship/ })).toBeVisible()
  await expect(dialog(page).getByLabel('Parent')).toHaveValue(`Billing ${key}`)
  await dialog(page).getByLabel('Child').fill(`Server ${key}`)
  await dialog(page).getByRole('option', { name: `Server ${key}` }).click()
  await dialog(page).getByLabel('Kind').fill('Runs')
  await dialog(page).getByRole('option', { name: 'Runs on::Runs' }).click()
  await dialog(page).getByRole('button', { name: 'Save' }).click()
  await expect(dialog(page).getByText(`Billing ${key} – Runs on – Server ${key}`)).toBeVisible()
  await checkPage(page)

  await dialog(page).getByRole('button', { name: `Server ${key}` }).click()
  await expect(dialog(page).getByRole('heading', { name: `Server ${key}` })).toBeVisible()
  await expect(page).toHaveURL(new RegExp(server))

  // A record that is edited shows the names of what it points to.
  const { result: edges } = await (await page.request.get(`/api/now/table/cmdb_rel_ci?sysparm_query=child=${server}`)).json()
  await open(page, `/records/cmdb_rel_ci?open=cmdb_rel_ci/${edges[0].sys_id}`)
  await dialog(page).getByRole('button', { name: 'Edit' }).click()
  await expect(dialog(page).getByLabel('Parent')).toHaveValue(`Billing ${key}`)
  await expect(dialog(page).getByLabel('Child')).toHaveValue(`Server ${key}`)
})
