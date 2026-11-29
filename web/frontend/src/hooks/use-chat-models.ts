import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { useTranslation } from "react-i18next"
import { toast } from "sonner"

import { type ModelInfo, getModels, setDefaultModel, updateModel } from "@/api/models"
import { showSaveSuccessOrRestartToast } from "@/lib/restart-required"
import { refreshGatewayState } from "@/store/gateway"

interface UseChatModelsOptions {
  isConnected: boolean
}

function isLocalModel(model: ModelInfo): boolean {
  const isLocalHostBase = Boolean(
    model.api_base?.includes("localhost") ||
    model.api_base?.includes("127.0.0.1"),
  )

  return (
    model.auth_method === "local" || (!model.auth_method && isLocalHostBase)
  )
}

const REASONING_LEVELS = new Set(["off", "low", "medium", "high", "xhigh", "adaptive"])

function isReasoningModel(model?: ModelInfo): boolean {
  const level = (model?.thinking_level ?? "").trim().toLowerCase()
  return Boolean(level) && REASONING_LEVELS.has(level)
}

export function useChatModels({ isConnected }: UseChatModelsOptions) {
  const { t } = useTranslation()
  const [modelList, setModelList] = useState<ModelInfo[]>([])
  const [defaultModelName, setDefaultModelName] = useState("")
  const [settingDefault, setSettingDefault] = useState(false)
  const setDefaultRequestIdRef = useRef(0)
  const loadModelsRequestIdRef = useRef(0)
  const setDefaultQueueRef = useRef<Promise<void>>(Promise.resolve())

  const syncDefaultModelName = useCallback((defaultModel: string) => {
    setDefaultModelName(defaultModel.trim())
  }, [])

  const loadModels = useCallback(async () => {
    try {
      const requestId = ++loadModelsRequestIdRef.current
      await setDefaultQueueRef.current.catch(() => {})
      if (requestId !== loadModelsRequestIdRef.current) return
      const data = await getModels()
      if (requestId !== loadModelsRequestIdRef.current) return
      setModelList(data.models)
      syncDefaultModelName(data.default_model)
    } catch {
      // silently fail
    }
  }, [syncDefaultModelName])

  useEffect(() => {
    const timerId = setTimeout(() => {
      void loadModels()
    }, 0)

    return () => clearTimeout(timerId)
  }, [isConnected, loadModels])

  const handleSetDefault = useCallback(
    async (modelName: string) => {
      if (modelName === defaultModelName) return
      const requestId = ++setDefaultRequestIdRef.current
      ++loadModelsRequestIdRef.current
      setSettingDefault(true)

      const request = setDefaultQueueRef.current
        .catch(() => {})
        .then(async () => {
          if (requestId !== setDefaultRequestIdRef.current) return
          await setDefaultModel(modelName)
          if (requestId !== setDefaultRequestIdRef.current) return
          const data = await getModels()
          if (requestId !== setDefaultRequestIdRef.current) return

          setModelList(data.models)
          syncDefaultModelName(data.default_model)
          const gateway = await refreshGatewayState({ force: true })
          if (requestId !== setDefaultRequestIdRef.current) return
          showSaveSuccessOrRestartToast(
            t,
            t("models.defaultChangeSuccess"),
            modelName,
            gateway?.restartRequired === true,
          )
        })
      setDefaultQueueRef.current = request
      try {
        await request
      } catch (err) {
        if (requestId !== setDefaultRequestIdRef.current) return
        console.error("Failed to set default model:", err)
        toast.error(err instanceof Error ? err.message : t("models.loadError"))
      } finally {
        if (requestId === setDefaultRequestIdRef.current) {
          setSettingDefault(false)
        }
      }
    },
    [defaultModelName, syncDefaultModelName, t],
  )

  const defaultSelectableModels = useMemo(() => {
    const modelsByAlias = new Map<string, ModelInfo[]>()
    for (const model of modelList) {
      const entries = modelsByAlias.get(model.model_name) ?? []
      entries.push(model)
      modelsByAlias.set(model.model_name, entries)
    }
    return [...modelsByAlias.values()].flatMap((entries) =>
      entries.every(
        (model) =>
          model.default_model_allowed !== false &&
          model.is_virtual !== true &&
          model.status !== "unconfigured",
      )
        ? [entries.find((model) => model.available) ?? entries[0]]
        : [],
    )
  }, [modelList])

  const hasAvailableModels = useMemo(
    () => defaultSelectableModels.some((m) => m.available),
    [defaultSelectableModels],
  )

  const oauthModels = useMemo(
    () =>
      defaultSelectableModels.filter(
        (m) => m.available && m.auth_method === "oauth",
      ),
    [defaultSelectableModels],
  )

  const localModels = useMemo(
    () => defaultSelectableModels.filter((m) => m.available && isLocalModel(m)),
    [defaultSelectableModels],
  )

  const apiKeyModels = useMemo(
    () =>
      defaultSelectableModels.filter(
        (m) => m.available && m.auth_method !== "oauth" && !isLocalModel(m),
      ),
    [defaultSelectableModels],
  )

  const selectedModel = useMemo(
    () => defaultSelectableModels.find((m) => m.model_name === defaultModelName),
    [defaultSelectableModels, defaultModelName],
  )

  const reasoningSupported = useMemo(
    () => isReasoningModel(selectedModel),
    [selectedModel],
  )

  const reasoningEnabled = useMemo(
    () =>
      reasoningSupported &&
      (selectedModel?.thinking_level ?? "").trim().toLowerCase() !== "off",
    [reasoningSupported, selectedModel],
  )

  const [togglingReasoning, setTogglingReasoning] = useState(false)
  const reasoningLevelMemoryRef = useRef<Record<string, string>>({})

  const handleToggleReasoning = useCallback(
    async (next: boolean) => {
      if (!selectedModel) return
      const key = selectedModel.model_name
      const current = (selectedModel.thinking_level ?? "").trim().toLowerCase()
      let level: string
      if (next) {
        level =
          reasoningLevelMemoryRef.current[key] ||
          (current && current !== "off" ? current : "medium")
      } else {
        if (current && current !== "off") {
          reasoningLevelMemoryRef.current[key] = current
        }
        level = "off"
      }
      setTogglingReasoning(true)
      try {
        await updateModel(selectedModel.index, { thinking_level: level })
        const data = await getModels()
        setModelList(data.models)
        syncDefaultModelName(data.default_model)
        await refreshGatewayState({ force: true })
      } catch (err) {
        console.error("Failed to toggle reasoning:", err)
        toast.error(err instanceof Error ? err.message : t("models.loadError"))
      } finally {
        setTogglingReasoning(false)
      }
    },
    [selectedModel, syncDefaultModelName, t],
  )

  return {
    defaultModelName,
    hasAvailableModels,
    apiKeyModels,
    oauthModels,
    localModels,
    settingDefault,
    handleSetDefault,
    reasoningSupported,
    reasoningEnabled,
    togglingReasoning,
    handleToggleReasoning,
  }
}
