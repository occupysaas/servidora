import type { Reply } from '../api/client'
import { setRule, type Rule as ApprovalRule } from '../approvals/api'
import { setQuestions, setSteps, type Question, type Step } from '../catalog/api'
import { setSettings } from '../changes/api'
import { updateFlow, type Flow } from '../flows/api'
import { saveEmailSettings, saveEmailTemplate, type EmailSettings, type EmailTemplateUpdate } from '../email/api'
import { changeField, changeTable, getTable, setAssignmentRules, setForm, setRules, setSaveRules, type Arrangement, type AssignmentRule, type Own, type Rule, type SaveRule } from './api'

export interface Entry {
  id: number
  at: string
  by: string
  action: 'table_created' | 'table_changed' | 'form_changed' | 'field_added' | 'field_changed' | 'rules_changed' | 'save_rules_changed' | 'assignment_rules_changed' | 'questions_changed' | 'steps_changed' | 'approval_changed' | 'email_settings_changed' | 'email_template_changed' | 'email_token_changed' | 'flow_created' | 'flow_changed' | 'flow_deleted' | 'sla_schedule_changed' | 'sla_definition_changed' | 'report_changed' | 'dashboard_changed' | 'imported' | 'gidora_changed' | 'record_created' | 'record_changed' | 'record_deleted'
  table: string
  record?: string
  detail: Record<string, unknown>
}

/** Changes of records, imports, external credentials, reports and service levels can't be undone from the log. */
export const canUndo = (e: Entry) => !/^(record|sla)_/.test(e.action) && e.action !== 'imported' && e.action !== 'gidora_changed' && e.action !== 'email_token_changed' && e.action !== 'flow_deleted' && e.action !== 'report_changed' && e.action !== 'dashboard_changed'

/** Puts back what an entry of the log changed. Something new is hidden,
 * because tables and fields are never deleted. */
export async function undo(e: Entry): Promise<Reply<unknown>> {
  switch (e.action) {
    case 'table_created': return changeTable(e.table, { hidden: true })
    case 'table_changed': return changeTable(e.table, e.detail.old as { label?: string; hidden?: boolean })
    case 'form_changed': return setForm(e.table, (e.detail.old as Arrangement | null) ?? { sections: [], hidden: [] })
    case 'rules_changed': return setRules(e.table, e.detail.old as Rule[], e.detail.new as Rule[])
    case 'save_rules_changed': return setSaveRules(e.table, e.detail.old as SaveRule[], e.detail.new as SaveRule[])
    case 'assignment_rules_changed': return setAssignmentRules(e.table, e.detail.old as AssignmentRule[], e.detail.new as AssignmentRule[])
    case 'questions_changed': return setQuestions(e.record!, e.detail.old as Question[], e.detail.revision as number)
    case 'steps_changed': return setSteps(e.record!, e.detail.old as Step[], e.detail.revision as number)
    case 'approval_changed': {
      const old = e.detail.old as ApprovalRule | null
      return e.record ? setRule(e.record, old) : setSettings(old)
    }
    case 'flow_created': {
      const created = e.detail.new as Flow
      return updateFlow(e.record!, {
        name: created.name, description: created.description, table: created.table,
        triggerEvent: created.triggerEvent, triggerCondition: created.triggerCondition,
        steps: created.steps, active: false,
      })
    }
    case 'flow_changed': {
      const old = e.detail.old as Flow
      return updateFlow(e.record!, {
        name: old.name, description: old.description, table: old.table,
        triggerEvent: old.triggerEvent, triggerCondition: old.triggerCondition,
        steps: old.steps, active: old.active, revision: e.detail.revision as number,
      })
    }
    case 'email_settings_changed': return saveEmailSettings(e.detail.old as EmailSettings)
    case 'email_template_changed': return saveEmailTemplate(e.detail.name as string, e.detail.old as EmailTemplateUpdate)
    case 'field_added': return changeField(e.table, e.detail.field as string, { hidden: true, mandatory: false })
    case 'field_changed': {
      const old = e.detail.old as Own
      const now = await getTable(e.table)
      const field = now.data?.fields.find((f) => f.name === e.detail.field)
      if (!field) return now
      // Text never gets shorter and choices never go away. Later ones become inactive.
      const before = new Set(old.choices?.map((c) => c.value))
      const later = (field.choices ?? []).filter((c) => !before.has(c.value)).map((c) => ({ ...c, active: false }))
      return changeField(e.table, old.name, {
        label: old.label, mandatory: old.mandatory, hidden: !!old.hidden, ...(old.type === 'choice' ? { choices: [...(old.choices ?? []), ...later] } : {}),
      })
    }
  }
  throw new Error(e.action)
}
