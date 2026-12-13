import type { ModelLabelOption } from './types'

export interface ModelLabelGroup {
  id: string
  name: string
  models: ModelLabelOption[]
}

export function groupModelLabels(models: ModelLabelOption[]): ModelLabelGroup[] {
  const providers = new Map<string, ModelLabelGroup>()
  for (const model of models) {
    let provider = providers.get(model.provider_id)
    if (!provider) {
      provider = { id: model.provider_id, name: model.provider_type === 'chatgpt' ? `${model.provider_name} · 使用 ChatGPT 套餐` : model.provider_name, models: [] }
      providers.set(provider.id, provider)
    }
    provider.models.push(model)
  }
  return [...providers.values()]
}
