import { useTranslation } from "react-i18next"

import type { ModelInfo } from "@/api/models"
import { Switch } from "@/components/ui/switch"
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectSeparator,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"

interface ModelSelectorProps {
  defaultModelName: string
  apiKeyModels: ModelInfo[]
  oauthModels: ModelInfo[]
  localModels: ModelInfo[]
  disabled?: boolean
  onValueChange: (modelName: string) => void
  reasoningSupported?: boolean
  reasoningEnabled?: boolean
  reasoningBusy?: boolean
  onToggleReasoning?: (next: boolean) => void
}

export function ModelSelector({
  defaultModelName,
  apiKeyModels,
  oauthModels,
  localModels,
  disabled = false,
  onValueChange,
  reasoningSupported = false,
  reasoningEnabled = false,
  reasoningBusy = false,
  onToggleReasoning,
}: ModelSelectorProps) {
  const { t } = useTranslation()
  const rawDefaultModel =
    defaultModelName &&
    ![...apiKeyModels, ...oauthModels, ...localModels].some(
      (model) => model.model_name === defaultModelName,
    )
      ? defaultModelName
      : ""

  return (
    <div className="flex items-center gap-2">
      <Select
      value={defaultModelName}
      onValueChange={onValueChange}
      disabled={disabled}
    >
      <SelectTrigger
        size="sm"
        className="text-muted-foreground hover:text-foreground focus-visible:border-input h-8 max-w-[160px] min-w-[80px] bg-transparent shadow-none focus-visible:ring-0 sm:max-w-[220px]"
      >
        <SelectValue placeholder={t("chat.noModel")} />
      </SelectTrigger>
      <SelectContent position="popper" align="start">
        {rawDefaultModel && (
          <SelectItem value={rawDefaultModel}>{rawDefaultModel}</SelectItem>
        )}
        {rawDefaultModel &&
          (apiKeyModels.length > 0 ||
            oauthModels.length > 0 ||
            localModels.length > 0) && <SelectSeparator />}
        {apiKeyModels.length > 0 && (
          <SelectGroup>
            <SelectLabel>{t("chat.modelGroup.apikey")}</SelectLabel>
            {apiKeyModels.map((model) => (
              <SelectItem key={model.index} value={model.model_name}>
                {model.model_name}
              </SelectItem>
            ))}
          </SelectGroup>
        )}
        {apiKeyModels.length > 0 &&
          (oauthModels.length > 0 || localModels.length > 0) && (
            <SelectSeparator />
          )}

        {oauthModels.length > 0 && (
          <SelectGroup>
            <SelectLabel>{t("chat.modelGroup.oauth")}</SelectLabel>
            {oauthModels.map((model) => (
              <SelectItem key={model.index} value={model.model_name}>
                {model.model_name}
              </SelectItem>
            ))}
          </SelectGroup>
        )}
        {oauthModels.length > 0 &&
          (localModels.length > 0 || apiKeyModels.length > 0) && (
            <SelectSeparator />
          )}

        {localModels.length > 0 && (
          <SelectGroup>
            <SelectLabel>{t("chat.modelGroup.local")}</SelectLabel>
            {localModels.map((model) => (
              <SelectItem key={model.index} value={model.model_name}>
                {model.model_name}
              </SelectItem>
            ))}
          </SelectGroup>
        )}
      </SelectContent>
    </Select>
      {reasoningSupported && (
        <label className="text-muted-foreground flex items-center gap-1.5 text-xs whitespace-nowrap">
          <Switch
            size="sm"
            checked={Boolean(reasoningEnabled)}
            disabled={disabled || Boolean(reasoningBusy)}
            onCheckedChange={(checked) => onToggleReasoning?.(checked)}
            aria-label={t("chat.reasoning")}
          />
          <span className="hidden sm:inline">{t("chat.reasoning")}</span>
        </label>
      )}
    </div>
  )
}
