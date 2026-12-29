import {
  ApiOutlined as TestIcon,
  ArrowDownOutlined,
  ArrowUpOutlined,
  CheckCircleFilled,
  CloseCircleFilled,
  CloudDownloadOutlined,
  CodeOutlined,
  DeleteOutlined,
  DownOutlined as MenuIcon,
  EditOutlined as EditIcon,
  GlobalOutlined,
  LoadingOutlined,
  PlusOutlined,
  RobotOutlined,
} from '@ant-design/icons';
import {
  App,
  AutoComplete,
  Button,
  Card,
  Checkbox,
  Collapse,
  Drawer,
  Dropdown,
  Flex,
  Form,
  Input,
  InputNumber,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api, displayTime, json } from '../api';
import { HubEmptyState, InlineHelp, MetaText, UnifiedErrorPanel, scrollToFirstFormError } from './console/feedback';
import { ACTION_ICONS } from './console/icons';
import { buildConfirmCopy, formatDuration, sanitizeSensitiveText } from './console/terminology';

export type AIConfigItem = {
  id: string;
  providerId?: string;
  providerName?: string;
  name: string;
  baseUrl: string;
  hasApiKey: boolean;
  apiKeyHint: string;
  model: string;
  vision: boolean;
  maxTokens?: number;
  contextWindow?: number;
  isDefault: boolean;
  updatedAt: string;
};

export type AIProviderItem = {
  id: string;
  name: string;
  baseUrl: string;
  hasApiKey: boolean;
  apiKeyHint: string;
  updatedAt: string;
  models: AIConfigItem[];
};

export function buildGroupedModelOptions(configs: AIConfigItem[]): Array<{value:string;name:string;label:string} | {label:string;options:{value:string;name:string;label:string}[]}> {
  const groups = new Map<string, AIConfigItem[]>();
  for (const c of configs) {
    const key = (c.providerName || '').trim() || '其他服务商';
    const list = groups.get(key);
    if (list) list.push(c);
    else groups.set(key, [c]);
  }
  const formatOption = (c: AIConfigItem) => ({
    value: c.id,
    name: c.name,
    label: c.name === c.model ? c.model : `${c.name} (${c.model})`,
  });
  if (groups.size <= 1) {
    return configs.map(formatOption);
  }
  return Array.from(groups.entries()).map(([providerName, items]) => ({
    label: providerName,
    options: items.map(formatOption),
  }));
}

type ProviderPresetModel = {
  name: string;
  model: string;
  vision: boolean;
  contextWindow?: number;
};

type ProviderPreset = {
  key: string;
  label: string;
  name: string;
  baseUrl: string;
  models: ProviderPresetModel[];
};

export const AI_PROVIDER_PRESETS: ProviderPreset[] = [
  {
    key: 'qwen',
    label: '通义千问',
    name: '通义千问',
    baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
    models: [
      { name: 'qwen-vl-max', model: 'qwen-vl-max', vision: true, contextWindow: 131072 },
      { name: 'qwen-plus', model: 'qwen-plus', vision: false, contextWindow: 131072 },
    ],
  },
  {
    key: 'zhipu',
    label: '智谱 GLM',
    name: '智谱 GLM',
    baseUrl: 'https://open.bigmodel.cn/api/paas/v4',
    models: [
      { name: 'glm-4v-plus', model: 'glm-4v-plus', vision: true, contextWindow: 131072 },
      { name: 'glm-4-plus', model: 'glm-4-plus', vision: false, contextWindow: 131072 },
    ],
  },
  {
    key: 'openai',
    label: 'OpenAI',
    name: 'OpenAI',
    baseUrl: 'https://api.openai.com/v1',
    models: [
      { name: 'gpt-4o', model: 'gpt-4o', vision: true, contextWindow: 128000 },
      { name: 'gpt-4o-mini', model: 'gpt-4o-mini', vision: true, contextWindow: 128000 },
    ],
  },
  {
    key: 'deepseek',
    label: 'DeepSeek',
    name: 'DeepSeek',
    baseUrl: 'https://api.deepseek.com/v1',
    models: [
      { name: 'deepseek-chat', model: 'deepseek-chat', vision: false, contextWindow: 65536 },
      { name: 'deepseek-reasoner', model: 'deepseek-reasoner', vision: false, contextWindow: 65536 },
    ],
  },
  {
    key: 'ollama',
    label: '本地 Ollama',
    name: '本地 Ollama',
    baseUrl: 'http://127.0.0.1:11434/v1',
    models: [
      { name: 'qwen2.5vl:7b', model: 'qwen2.5vl:7b', vision: true, contextWindow: 32768 },
    ],
  },
];

type TestState = {
  status: 'testing' | 'ok' | 'error';
  latencyMs?: number;
  message?: string;
  ticket: number;
};

type SearchEngineKey = 'tavily' | 'searxng' | 'bing' | 'wikipedia' | 'native';

type SearchEngineTestState = {
  status: 'testing' | 'ok' | 'error';
  latencyMs?: number;
  count?: number;
  error?: string;
};

type AISearchConfig = {
  order: SearchEngineKey[];
  hasTavilyApiKey: boolean;
  tavilyApiKeyHint: string;
  tavilyFromEnv: boolean;
  searxngUrl: string;
  searxngFromEnv: boolean;
  searxngEnvUrl?: string;
  updatedAt?: string;
};

type AISandboxConfig = {
  enabled: boolean;
  baseUrl: string;
  urlFromEnv: boolean;
  envBaseUrl?: string;
  autoDetected?: boolean;
  detectedUrl?: string;
  hasApiKey: boolean;
  apiKeyHint: string;
  keyFromEnv: boolean;
  updatedAt?: string;
};

const SEARCH_ENGINE_META: Record<SearchEngineKey, { label: string; desc: string }> = {
  tavily: { label: 'Tavily', desc: '专为 AI 设计的联网搜索（需配置 Tavily API Key）' },
  searxng: { label: 'SearXNG', desc: '自建聚合搜索引擎（需配置 SearXNG 服务地址）' },
  bing: { label: 'Bing', desc: '必应公开搜索（免配置）' },
  wikipedia: { label: 'Wikipedia', desc: '中文维基百科公开词条检索（免配置）' },
  native: { label: '模型原生搜索', desc: '复用当前默认模型的 /responses web_search 能力' },
};

const ALL_SEARCH_ENGINES: SearchEngineKey[] = ['tavily', 'searxng', 'bing', 'wikipedia', 'native'];

export default function AISettings() {
  const { message, modal } = App.useApp();
  const [providers, setProviders] = useState<AIProviderItem[]>([]);
  const configs = useMemo(() => providers.flatMap((p) => p.models), [providers]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');

  // Provider drawer state
  const [providerOpen, setProviderOpen] = useState(false);
  const [editingProvider, setEditingProvider] = useState<AIProviderItem | null>(null);
  const [providerSaving, setProviderSaving] = useState(false);
  const [providerSaveError, setProviderSaveError] = useState('');
  const [providerDirty, setProviderDirty] = useState(false);
  const [providerManualFields, setProviderManualFields] = useState<Set<string>>(() => new Set());
  const [clearKey, setClearKey] = useState(false);
  const [providerForm] = Form.useForm();

  // Model drawer state
  const [modelOpen, setModelOpen] = useState(false);
  const [targetProvider, setTargetProvider] = useState<AIProviderItem | null>(null);
  const [editingModel, setEditingModel] = useState<AIConfigItem | null>(null);
  const [modelSaving, setModelSaving] = useState(false);
  const [modelSaveError, setModelSaveError] = useState('');
  const [modelDirty, setModelDirty] = useState(false);
  const [modelForm] = Form.useForm();

  // Remote /models discovery state
  const [fetchedModels, setFetchedModels] = useState<string[]>([]);
  const [fetchingModels, setFetchingModels] = useState(false);
  const [fetchedFilter, setFetchedFilter] = useState('');
  const [selectedBatchModels, setSelectedBatchModels] = useState<string[]>([]);
  const watchedProviderModels = Form.useWatch('models', providerForm) as Array<{ model?: string }> | undefined;

  const [testStates, setTestStates] = useState<Record<string, TestState>>({});
  const [switchingDefaultId, setSwitchingDefaultId] = useState<string | null>(null);
  const testTicketRef = useRef(0);

  // Web search channel settings state
  const [searchCfg, setSearchCfg] = useState<AISearchConfig | null>(null);
  const [searchOrder, setSearchOrder] = useState<SearchEngineKey[]>(ALL_SEARCH_ENGINES);
  const [tavilyKeyInput, setTavilyKeyInput] = useState('');
  const [clearTavilyKey, setClearTavilyKey] = useState(false);
  const [searxngUrlInput, setSearxngUrlInput] = useState('');
  const [searchLoading, setSearchLoading] = useState(true);
  const [searchSaving, setSearchSaving] = useState(false);
  const [searchTesting, setSearchTesting] = useState(false);
  const [searchTestStates, setSearchTestStates] = useState<Partial<Record<SearchEngineKey, SearchEngineTestState>>>({});

  // AIO Sandbox settings state
  const [sandboxCfg, setSandboxCfg] = useState<AISandboxConfig | null>(null);
  const [sandboxEnabled, setSandboxEnabled] = useState(false);
  const [sandboxUrlInput, setSandboxUrlInput] = useState('');
  const [sandboxKeyInput, setSandboxKeyInput] = useState('');
  const [clearSandboxKey, setClearSandboxKey] = useState(false);
  const [sandboxLoading, setSandboxLoading] = useState(true);
  const [sandboxSaving, setSandboxSaving] = useState(false);
  const [sandboxTesting, setSandboxTesting] = useState(false);
  const [sandboxTestState, setSandboxTestState] = useState<{ status: 'testing' | 'ok' | 'error'; latencyMs?: number; homeDir?: string; error?: string } | null>(null);

  const loadSandboxConfig = useCallback(async () => {
    setSandboxLoading(true);
    try {
      const res = await api<AISandboxConfig>('/ai/sandbox-config');
      setSandboxCfg(res);
      setSandboxEnabled(Boolean(res.enabled));
      setSandboxUrlInput(res.baseUrl ?? '');
      setSandboxKeyInput('');
      setClearSandboxKey(false);
    } catch {
      // Keep defaults if endpoint not ready
    } finally {
      setSandboxLoading(false);
    }
  }, []);

  const loadSearchConfig = useCallback(async () => {
    setSearchLoading(true);
    try {
      const res = await api<AISearchConfig>('/ai/search-config');
      setSearchCfg(res);
      setSearchOrder(Array.isArray(res.order) ? res.order : ALL_SEARCH_ENGINES);
      setSearxngUrlInput(res.searxngUrl ?? '');
      setTavilyKeyInput('');
      setClearTavilyKey(false);
    } catch {
      // Keep defaults if endpoint not ready
    } finally {
      setSearchLoading(false);
    }
  }, []);

  const refresh = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api<{ providers: AIProviderItem[] }>('/ai/providers');
      setProviders(res.providers ?? []);
      setLoadError('');
    } catch (err) {
      setLoadError((err as Error).message);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void refresh();
    void loadSearchConfig();
    void loadSandboxConfig();
  }, [refresh, loadSearchConfig, loadSandboxConfig]);

  const handleSaveSandboxConfig = async () => {
    setSandboxSaving(true);
    setSandboxTestState(null);
    try {
      const body: Record<string, unknown> = {
        enabled: sandboxEnabled,
        baseUrl: sandboxUrlInput.trim(),
        clearApiKey: clearSandboxKey,
      };
      if (!clearSandboxKey && sandboxKeyInput.trim()) {
        body.apiKey = sandboxKeyInput.trim();
      }
      const res = await api<AISandboxConfig>('/ai/sandbox-config', json('PUT', body));
      setSandboxCfg(res);
      setSandboxEnabled(Boolean(res.enabled));
      setSandboxUrlInput(res.baseUrl ?? '');
      setSandboxKeyInput('');
      setClearSandboxKey(false);
      message.success('已保存沙箱配置');
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setSandboxSaving(false);
    }
  };

  const handleTestSandboxConfig = async () => {
    setSandboxTesting(true);
    setSandboxTestState({ status: 'testing' });
    try {
      const res = await api<{ ok: boolean; latencyMs?: number; homeDir?: string; error?: string }>(
        '/ai/sandbox-config/test',
        json('POST', {
          baseUrl: sandboxUrlInput.trim(),
          apiKey: clearSandboxKey ? '' : sandboxKeyInput.trim(),
          clearApiKey: clearSandboxKey,
        }),
      );
      setSandboxTestState(
        res.ok
          ? { status: 'ok', latencyMs: res.latencyMs, homeDir: res.homeDir }
          : { status: 'error', latencyMs: res.latencyMs, error: res.error || '连通性测试失败' },
      );
    } catch (err) {
      setSandboxTestState({ status: 'error', error: (err as Error).message });
    } finally {
      setSandboxTesting(false);
    }
  };

  const toggleSearchEngine = (engine: SearchEngineKey, enabled: boolean) => {
    setSearchOrder((prev) => {
      if (enabled) return prev.includes(engine) ? prev : [...prev, engine];
      return prev.filter((e) => e !== engine);
    });
    if (!enabled) {
      setSearchTestStates((prev) => {
        const next = { ...prev };
        delete next[engine];
        return next;
      });
    }
  };

  const moveSearchEngine = (engine: SearchEngineKey, delta: -1 | 1) => {
    setSearchOrder((prev) => {
      const idx = prev.indexOf(engine);
      if (idx < 0) return prev;
      const nextIdx = idx + delta;
      if (nextIdx < 0 || nextIdx >= prev.length) return prev;
      const copy = [...prev];
      [copy[idx], copy[nextIdx]] = [copy[nextIdx], copy[idx]];
      return copy;
    });
  };

  const handleSaveSearchConfig = async () => {
    setSearchSaving(true);
    setSearchTestStates({});
    try {
      const body: Record<string, unknown> = {
        order: searchOrder,
        searxngUrl: searxngUrlInput.trim(),
        clearTavilyApiKey: clearTavilyKey,
      };
      if (!clearTavilyKey && tavilyKeyInput.trim()) {
        body.tavilyApiKey = tavilyKeyInput.trim();
      }
      const res = await api<AISearchConfig>('/ai/search-config', json('PUT', body));
      setSearchCfg(res);
      setSearchOrder(res.order ?? []);
      setSearxngUrlInput(res.searxngUrl ?? '');
      setTavilyKeyInput('');
      setClearTavilyKey(false);
      message.success('已保存联网搜索渠道配置');
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setSearchSaving(false);
    }
  };

  const handleTestSearchConfig = async () => {
    if (searchOrder.length === 0) {
      message.warning('请先启用至少一个联网搜索渠道');
      return;
    }
    setSearchTesting(true);
    const pending: Partial<Record<SearchEngineKey, SearchEngineTestState>> = {};
    for (const eng of searchOrder) pending[eng] = { status: 'testing' };
    setSearchTestStates(pending);
    try {
      const res = await api<{
        ok: boolean;
        results?: Array<{ engine: SearchEngineKey; ok: boolean; latencyMs?: number; count?: number; error?: string }>;
      }>(
        '/ai/search-config/test',
        json('POST', {
          query: 'Android ADB',
          order: searchOrder,
          tavilyApiKey: clearTavilyKey ? '' : tavilyKeyInput.trim(),
          clearTavilyApiKey: clearTavilyKey,
          searxngUrl: searxngUrlInput.trim(),
        }),
      );
      const next: Partial<Record<SearchEngineKey, SearchEngineTestState>> = {};
      for (const item of res.results ?? []) {
        next[item.engine] = item.ok
          ? { status: 'ok', latencyMs: item.latencyMs, count: item.count }
          : { status: 'error', latencyMs: item.latencyMs, error: item.error || '不可用' };
      }
      setSearchTestStates(next);
    } catch (err) {
      const errMsg = (err as Error).message;
      const failed: Partial<Record<SearchEngineKey, SearchEngineTestState>> = {};
      for (const eng of searchOrder) failed[eng] = { status: 'error', error: errMsg };
      setSearchTestStates(failed);
    } finally {
      setSearchTesting(false);
    }
  };

  const configsRef = useRef(configs);
  configsRef.current = configs;

  const inferVisionCapability = (modelId: string) =>
    /(?:^|[-_/.])(vl|vision|qvq|llava|pixtral|internvl|minicpm-v|gpt-4o|gpt-4\.1|gpt-5|claude-3|claude-4|gemini|glm-4(?:\.\d+)?v|o[34])(?:$|[-_/.:\d])/i.test(modelId);

  const openProviderDrawer = (provider?: AIProviderItem) => {
    setEditingProvider(provider ?? null);
    setProviderSaveError('');
    setProviderDirty(false);
    setClearKey(false);
    setProviderManualFields(new Set());
    setFetchedModels([]);
    setFetchedFilter('');
    setSelectedBatchModels([]);
    providerForm.resetFields();
    if (provider) {
      providerForm.setFieldsValue({
        name: provider.name,
        baseUrl: provider.baseUrl,
        apiKey: '',
      });
    } else {
      providerForm.setFieldsValue({
        name: '',
        baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
        apiKey: '',
        models: [
          {
            model: 'qwen-vl-max',
            name: '',
            vision: true,
            contextWindow: 131072,
            maxTokens: undefined,
            isDefault: configs.length === 0,
          },
        ],
      });
    }
    setProviderOpen(true);
  };

  const openModelDrawer = (provider: AIProviderItem, model?: AIConfigItem) => {
    setTargetProvider(provider);
    setEditingModel(model ?? null);
    setModelSaveError('');
    setModelDirty(false);
    setFetchedModels([]);
    setFetchedFilter('');
    setSelectedBatchModels([]);
    modelForm.resetFields();
    if (model) {
      modelForm.setFieldsValue({
        model: model.model,
        name: model.name === model.model ? '' : model.name,
        vision: model.vision,
        contextWindow: model.contextWindow || undefined,
        maxTokens: model.maxTokens && model.maxTokens > 0 ? model.maxTokens : undefined,
        isDefault: model.isDefault,
      });
    } else {
      modelForm.setFieldsValue({
        model: '',
        name: '',
        vision: true,
        contextWindow: undefined,
        maxTokens: undefined,
        isDefault: configs.length === 0,
      });
    }
    setModelOpen(true);
  };

  // Apply provider preset without overwriting fields the user has manually edited.
  const applyPreset = (preset: ProviderPreset) => {
    const patch: Record<string, unknown> = {};
    if (!providerManualFields.has('name') || !providerForm.getFieldValue('name')) patch.name = preset.name;
    if (!providerManualFields.has('baseUrl') || !providerForm.getFieldValue('baseUrl')) patch.baseUrl = preset.baseUrl;
    if (!editingProvider && !providerManualFields.has('models')) {
      patch.models = preset.models.map((m, idx) => ({
        model: m.model,
        name: m.name === m.model ? '' : m.name,
        vision: m.vision,
        contextWindow: m.contextWindow,
        maxTokens: undefined,
        isDefault: configs.length === 0 && idx === 0,
      }));
    }
    providerForm.setFieldsValue(patch);
    setProviderDirty(true);
  };

  const requestCloseProviderDrawer = () => {
    if (providerSaving) return;
    if (!providerDirty) {
      setProviderOpen(false);
      return;
    }
    modal.confirm({
      title: '放弃未保存的服务商配置？',
      content: '当前表单存在尚未保存的修改，关闭后将丢失这些输入。',
      okText: '放弃修改',
      okButtonProps: { danger: true },
      cancelText: '继续编辑',
      onOk: () => {
        setProviderDirty(false);
        setProviderOpen(false);
      },
    });
  };

  const requestCloseModelDrawer = () => {
    if (modelSaving) return;
    if (!modelDirty) {
      setModelOpen(false);
      return;
    }
    modal.confirm({
      title: '放弃未保存的模型配置？',
      content: '当前表单存在尚未保存的修改，关闭后将丢失这些输入。',
      okText: '放弃修改',
      okButtonProps: { danger: true },
      cancelText: '继续编辑',
      onOk: () => {
        setModelDirty(false);
        setModelOpen(false);
      },
    });
  };

  const handleFetchModels = async (opts: { providerId?: string; baseUrl?: string; apiKey?: string }) => {
    setFetchingModels(true);
    try {
      const endpoint = opts.providerId ? `/ai/providers/${opts.providerId}/fetch-models` : '/ai/providers/fetch-models';
      const body: Record<string, string> = {};
      if (opts.baseUrl?.trim()) body.baseUrl = opts.baseUrl.trim();
      if (opts.apiKey?.trim()) body.apiKey = opts.apiKey.trim();
      const res = await api<{ models: string[] }>(endpoint, json('POST', body));
      const list = res.models ?? [];
      setFetchedModels(list);
      setFetchedFilter('');
      if (list.length === 0) {
        message.info('接口未返回可用模型列表，可手动输入模型 ID');
      } else {
        message.success(`已查询到 ${list.length} 个可用模型，可直接勾选`);
      }
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setFetchingModels(false);
    }
  };

  const toggleProviderFetchedModel = (modelId: string, checked: boolean) => {
    const current: Array<Record<string, unknown>> = Array.isArray(providerForm.getFieldValue('models'))
      ? [...providerForm.getFieldValue('models')]
      : [];
    if (checked) {
      if (current.some((m) => String(m?.model ?? '').trim() === modelId)) return;
      const nonEmpty = current.filter((m) => String(m?.model ?? '').trim() !== '');
      nonEmpty.push({
        model: modelId,
        name: '',
        vision: inferVisionCapability(modelId),
        contextWindow: undefined,
        maxTokens: undefined,
        isDefault: configs.length === 0 && nonEmpty.length === 0,
      });
      providerForm.setFieldValue('models', nonEmpty);
    } else {
      const next = current.filter((m) => String(m?.model ?? '').trim() !== modelId);
      providerForm.setFieldValue('models', next);
    }
    setProviderDirty(true);
    setProviderManualFields((prev) => new Set(prev).add('models'));
  };

  const toggleBatchModel = (modelId: string, checked: boolean) => {
    setSelectedBatchModels((prev) => {
      if (checked) return prev.includes(modelId) ? prev : [...prev, modelId];
      return prev.filter((id) => id !== modelId);
    });
    setModelDirty(true);
  };

  const handleSaveProvider = async () => {
    let values;
    try {
      values = await providerForm.validateFields();
    } catch (err) {
      scrollToFirstFormError(providerForm, (err as { errorFields?: { name: (string | number)[] }[] }).errorFields);
      return;
    }
    setProviderSaving(true);
    setProviderSaveError('');
    try {
      const body: Record<string, unknown> = {
        name: String(values.name).trim(),
        baseUrl: String(values.baseUrl).trim(),
      };
      if (editingProvider && clearKey) {
        body.clearApiKey = true;
      } else if (values.apiKey && String(values.apiKey).trim() !== '') {
        body.apiKey = String(values.apiKey).trim();
      }
      if (!editingProvider && Array.isArray(values.models)) {
        const cleaned = values.models
          .filter((m: Record<string, unknown> | undefined) => m && String(m.model ?? '').trim() !== '')
          .map((m: Record<string, unknown>) => ({
            model: String(m.model).trim(),
            name: String(m.name ?? '').trim(),
            vision: m.vision !== false,
            contextWindow: typeof m.contextWindow === 'number' && m.contextWindow > 0 ? Math.round(m.contextWindow) : 0,
            maxTokens: typeof m.maxTokens === 'number' && m.maxTokens > 0 ? Math.round(m.maxTokens) : 0,
            isDefault: Boolean(m.isDefault),
          }));
        if (cleaned.length > 0) {
          body.models = cleaned;
        }
      } else if (editingProvider && selectedBatchModels.length > 0) {
        body.models = selectedBatchModels.map((id) => ({
          model: id,
          name: id,
          vision: inferVisionCapability(id),
          contextWindow: 0,
          maxTokens: 0,
          isDefault: false,
        }));
      }
      await api(
        editingProvider ? `/ai/providers/${editingProvider.id}` : '/ai/providers',
        json(editingProvider ? 'PUT' : 'POST', body),
      );
      if (editingProvider) {
        testTicketRef.current += 1;
        setTestStates((prev) => {
          const next = { ...prev };
          for (const m of editingProvider.models) delete next[m.id];
          return next;
        });
      }
      setProviderDirty(false);
      setProviderOpen(false);
      await refresh();
      message.success(editingProvider ? '已保存服务商配置' : '已添加服务商');
    } catch (err) {
      setProviderSaveError((err as Error).message);
    } finally {
      setProviderSaving(false);
    }
  };

  const handleSaveModel = async () => {
    if (!targetProvider && !editingModel) return;
    if (!editingModel && selectedBatchModels.length > 0 && targetProvider) {
      setModelSaving(true);
      setModelSaveError('');
      try {
        const rawManual = String(modelForm.getFieldValue('model') ?? '').trim();
        const manualName = String(modelForm.getFieldValue('name') ?? '').trim();
        const manualVision = Boolean(modelForm.getFieldValue('vision'));
        const contextWindow = modelForm.getFieldValue('contextWindow');
        const maxTokens = modelForm.getFieldValue('maxTokens');
        const isDefault = Boolean(modelForm.getFieldValue('isDefault'));
        const cw = typeof contextWindow === 'number' && contextWindow > 0 ? Math.round(contextWindow) : 0;
        const mt = typeof maxTokens === 'number' && maxTokens > 0 ? Math.round(maxTokens) : 0;

        const batch: Array<Record<string, unknown>> = selectedBatchModels.map((id, idx) => ({
          model: id,
          name: id,
          vision: inferVisionCapability(id),
          contextWindow: cw,
          maxTokens: mt,
          isDefault: isDefault && idx === 0,
        }));
        if (rawManual && !selectedBatchModels.includes(rawManual)) {
          batch.push({
            model: rawManual,
            name: manualName || rawManual,
            vision: manualVision,
            contextWindow: cw,
            maxTokens: mt,
            isDefault: false,
          });
        }
        await api(`/ai/providers/${targetProvider.id}/models`, json('POST', { models: batch }));
        setModelDirty(false);
        setModelOpen(false);
        setSelectedBatchModels([]);
        await refresh();
        message.success(`已添加 ${batch.length} 个模型`);
      } catch (err) {
        setModelSaveError((err as Error).message);
      } finally {
        setModelSaving(false);
      }
      return;
    }

    let values;
    try {
      values = await modelForm.validateFields();
    } catch (err) {
      scrollToFirstFormError(modelForm, (err as { errorFields?: { name: (string | number)[] }[] }).errorFields);
      return;
    }
    setModelSaving(true);
    setModelSaveError('');
    try {
      const modelId = String(values.model).trim();
      const displayName = String(values.name ?? '').trim() || modelId;
      const body: Record<string, unknown> = {
        name: displayName,
        model: modelId,
        vision: Boolean(values.vision),
        contextWindow: typeof values.contextWindow === 'number' && values.contextWindow > 0 ? Math.round(values.contextWindow) : 0,
        maxTokens: typeof values.maxTokens === 'number' && values.maxTokens > 0 ? Math.round(values.maxTokens) : 0,
        isDefault: Boolean(values.isDefault),
      };
      if (editingModel) {
        await api(`/ai/configs/${editingModel.id}`, json('PUT', body));
        testTicketRef.current += 1;
        setTestStates((prev) => {
          const next = { ...prev };
          delete next[editingModel.id];
          return next;
        });
      } else if (targetProvider) {
        await api(`/ai/providers/${targetProvider.id}/models`, json('POST', body));
      }
      setModelDirty(false);
      setModelOpen(false);
      await refresh();
      message.success(editingModel ? '已保存模型配置' : '已添加模型');
    } catch (err) {
      setModelSaveError((err as Error).message);
    } finally {
      setModelSaving(false);
    }
  };

  // Connection test with monotonic ticket guard so stale responses never overwrite newer tests or configs.
  const handleTest = async (item: AIConfigItem) => {
    const ticket = ++testTicketRef.current;
    const configUpdatedAt = item.updatedAt;
    setTestStates((prev) => ({ ...prev, [item.id]: { status: 'testing', ticket } }));
    try {
      const res = await api<{ ok: boolean; reply?: string; error?: string; latencyMs: number }>(`/ai/configs/${item.id}/test`, { method: 'POST' });
      setTestStates((prev) => {
        const current = prev[item.id];
        if (!current || current.ticket !== ticket) return prev;
        const latestItem = configsRef.current.find((c) => c.id === item.id);
        if (latestItem && latestItem.updatedAt !== configUpdatedAt) return prev;
        return {
          ...prev,
          [item.id]: res.ok
            ? { status: 'ok', latencyMs: res.latencyMs, message: sanitizeSensitiveText(res.reply || '连通正常'), ticket }
            : { status: 'error', latencyMs: res.latencyMs, message: sanitizeSensitiveText(res.error || '连接失败'), ticket },
        };
      });
    } catch (err) {
      setTestStates((prev) => {
        const current = prev[item.id];
        if (!current || current.ticket !== ticket) return prev;
        return {
          ...prev,
          [item.id]: { status: 'error', message: sanitizeSensitiveText((err as Error).message), ticket },
        };
      });
    }
  };

  const handleSetDefault = async (item: AIConfigItem) => {
    setSwitchingDefaultId(item.id);
    try {
      await api(`/ai/configs/${item.id}`, json('PUT', {
        name: item.name,
        model: item.model,
        vision: item.vision,
        contextWindow: item.contextWindow || 0,
        maxTokens: item.maxTokens || 0,
        isDefault: true,
      }));
      await refresh();
      message.success(`已将「${item.name}」设为默认模型`);
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setSwitchingDefaultId(null);
    }
  };

  const confirmDeleteModel = (item: AIConfigItem) => {
    const others = configs.filter((c) => c.id !== item.id);
    const consequences = item.isDefault
      ? [
          others.length > 0
            ? `「${item.name}」是当前全局默认模型，删除后系统会自动将默认模型切换至「${others[0].name}」。`
            : `「${item.name}」是最后一个已配置模型，删除后 AI 流程助手与失败诊断将暂时不可用。`,
        ]
      : ['删除后仅移除该模型，服务商连接与密钥及其他模型不受影响。'];
    const copy = buildConfirmCopy({
      action: '删除',
      target: item.name,
      consequences,
      irreversible: true,
    });
    modal.confirm({
      title: copy.title,
      content: copy.description,
      okText: copy.okText,
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: async () => {
        await api(`/ai/configs/${item.id}`, { method: 'DELETE' });
        await refresh();
        message.success(`已删除模型「${item.name}」`);
      },
    });
  };

  const confirmDeleteProvider = (provider: AIProviderItem) => {
    const remainingModels = configs.filter((c) => c.providerId !== provider.id);
    const hasDefault = provider.models.some((m) => m.isDefault);
    const consequences: string[] = [];
    if (provider.models.length > 0) {
      consequences.push(`将同时删除该服务商下的 ${provider.models.length} 个模型及其连接与密钥。`);
    } else {
      consequences.push('删除后该服务商连接与密钥将从服务端移除。');
    }
    if (hasDefault) {
      consequences.push(
        remainingModels.length > 0
          ? `当前默认模型位于该服务商下，删除后会自动切换至「${remainingModels[0].name}」。`
          : '删除后系统将暂无可用 AI 模型。',
      );
    }
    const copy = buildConfirmCopy({
      action: '删除服务商',
      target: provider.name,
      consequences,
      irreversible: true,
    });
    modal.confirm({
      title: copy.title,
      content: copy.description,
      okText: copy.okText,
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: async () => {
        await api(`/ai/providers/${provider.id}`, { method: 'DELETE' });
        await refresh();
        message.success(`已删除服务商「${provider.name}」`);
      },
    });
  };

  const [modelSearch, setModelSearch] = useState('');
  const defaultModel = configs.find((c) => c.isDefault);
  const query = modelSearch.trim().toLowerCase();
  const filteredProviders = useMemo(() => {
    if (!query) return providers;
    return providers
      .map((p) => {
        const providerMatches = [p.name, p.baseUrl].join(' ').toLowerCase().includes(query);
        const matchedModels = p.models.filter((m) => [m.name, m.model].join(' ').toLowerCase().includes(query));
        if (providerMatches) return p;
        if (matchedModels.length > 0) return { ...p, models: matchedModels };
        return null;
      })
      .filter((p): p is AIProviderItem => p !== null);
  }, [providers, query]);

  const renderFetchedModelPicker = (opts: {
    selectedIds: Set<string>;
    existingIds?: Set<string>;
    onToggle: (modelId: string, checked: boolean) => void;
  }) => {
    if (fetchedModels.length === 0) return null;
    const kw = fetchedFilter.trim().toLowerCase();
    const visible = kw ? fetchedModels.filter((id) => id.toLowerCase().includes(kw)) : fetchedModels;
    const existing = opts.existingIds ?? new Set<string>();
    return (
      <Card
        size="small"
        styles={{ body: { padding: 10 } }}
        style={{ background: 'var(--ant-color-fill-quaternary, rgba(0,0,0,0.02))' }}
      >
        <Flex vertical gap={8}>
          <Flex align="center" justify="space-between" gap={8} wrap>
            <Input
              size="small"
              allowClear
              style={{ flex: '1 1 180px', minWidth: 160 }}
              placeholder={`筛选已查询到的 ${fetchedModels.length} 个模型…`}
              value={fetchedFilter}
              onChange={(e) => setFetchedFilter(e.target.value)}
            />
            <Space size={6}>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                已选 {opts.selectedIds.size} 个
              </Typography.Text>
              <Button size="small" type="link" style={{ paddingInline: 4 }} onClick={() => setFetchedModels([])}>
                收起
              </Button>
            </Space>
          </Flex>
          <div style={{ maxHeight: 210, overflowY: 'auto', display: 'flex', flexDirection: 'column', gap: 4 }}>
            {visible.length === 0 ? (
              <Typography.Text type="secondary" style={{ fontSize: 12, padding: '8px 4px' }}>
                无匹配模型
              </Typography.Text>
            ) : (
              visible.map((id) => {
                const alreadyAdded = existing.has(id);
                const checked = alreadyAdded || opts.selectedIds.has(id);
                const isVision = inferVisionCapability(id);
                return (
                  <label
                    key={id}
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'space-between',
                      gap: 8,
                      padding: '4px 8px',
                      borderRadius: 6,
                      cursor: alreadyAdded ? 'not-allowed' : 'pointer',
                      opacity: alreadyAdded ? 0.55 : 1,
                      background: checked && !alreadyAdded ? 'var(--ant-color-primary-bg, rgba(23,105,83,0.08))' : 'transparent',
                    }}
                  >
                    <Space size={8} style={{ minWidth: 0, flex: 1 }}>
                      <Checkbox
                        checked={checked}
                        disabled={alreadyAdded}
                        onChange={(e) => opts.onToggle(id, e.target.checked)}
                      />
                      <Typography.Text code style={{ fontSize: 12, wordBreak: 'break-all' }}>
                        {id}
                      </Typography.Text>
                    </Space>
                    <Space size={4}>
                      {isVision && <Tag color="green" style={{ marginInlineEnd: 0 }}>视觉</Tag>}
                      {alreadyAdded && <Tag style={{ marginInlineEnd: 0 }}>已添加</Tag>}
                    </Space>
                  </label>
                );
              })
            )}
          </div>
        </Flex>
      </Card>
    );
  };

  return (
    <Flex vertical gap="middle">
      {loadError && <UnifiedErrorPanel error={loadError} onRetry={() => void refresh()} />}

      <Tabs
        defaultActiveKey="models"
        items={[
          {
            key: 'models',
            label: (
              <Space size={6}>
                <RobotOutlined />
                <span>模型配置</span>
              </Space>
            ),
            children: (
      <Card
        title={
          <Space size={8} wrap>
            <span>服务商与模型</span>
            {defaultModel && (
              <Tag color="blue">
                默认：{defaultModel.providerName ? `${defaultModel.providerName} / ` : ''}{defaultModel.name}
              </Tag>
            )}
          </Space>
        }
        extra={
          <Button type="primary" icon={ACTION_ICONS.add} onClick={() => openProviderDrawer()}>
            添加服务商
          </Button>
        }
      >
        {!loading && providers.length === 0 ? (
          <HubEmptyState
            kind="first_use"
            title="暂无 AI 服务商"
            description=""
            primaryAction={
              <Button type="primary" icon={ACTION_ICONS.add} onClick={() => openProviderDrawer()}>
                添加服务商
              </Button>
            }
          />
        ) : (
          <Flex vertical gap={14}>
            <Flex gap={10} wrap align="center">
              <Input.Search
                allowClear
                style={{ maxWidth: 300 }}
                placeholder="搜索服务商、模型名称或地址"
                value={modelSearch}
                onChange={(e) => setModelSearch(e.target.value)}
              />
              <MetaText value={`共 ${providers.length} 家服务商 · ${configs.length} 个模型`} />
            </Flex>

            {filteredProviders.length === 0 ? (
              <Typography.Text type="secondary" style={{ padding: '16px 0' }}>
                没有匹配「{modelSearch.trim()}」的服务商或模型
              </Typography.Text>
            ) : (
              filteredProviders.map((provider) => (
                <Card
                  key={provider.id}
                  size="small"
                  styles={{ body: { padding: provider.models.length > 0 ? 0 : 16 } }}
                  title={
                    <Flex align="center" gap={8} wrap>
                      <strong className="hub-long-text">{provider.name}</strong>
                      <Tag style={{ marginInlineEnd: 0 }}>{provider.models.length} 个模型</Tag>
                      {provider.hasApiKey ? (
                        <MetaText value={`Key: ${provider.apiKeyHint}`} />
                      ) : (
                        <Tag style={{ marginInlineEnd: 0 }}>免密钥</Tag>
                      )}
                      <Typography.Text code className="hub-long-text" style={{ fontSize: 12 }}>
                        {provider.baseUrl}
                      </Typography.Text>
                    </Flex>
                  }
                  extra={
                    <Space size={4}>
                      <Button
                        size="small"
                        icon={<PlusOutlined />}
                        onClick={() => openModelDrawer(provider)}
                      >
                        添加模型
                      </Button>
                      <Button
                        size="small"
                        type="link"
                        icon={<EditIcon />}
                        onClick={() => openProviderDrawer(provider)}
                      >
                        编辑
                      </Button>
                      <Button
                        size="small"
                        type="link"
                        danger
                        onClick={() => confirmDeleteProvider(provider)}
                      >
                        删除
                      </Button>
                    </Space>
                  }
                >
                  {provider.models.length === 0 ? (
                    <Flex align="center" justify="space-between" gap={12}>
                      <Typography.Text type="secondary">该服务商尚未添加模型</Typography.Text>
                      <Button size="small" type="link" icon={<PlusOutlined />} onClick={() => openModelDrawer(provider)}>
                        立即添加模型
                      </Button>
                    </Flex>
                  ) : (
                    <Table<AIConfigItem>
                      rowKey="id"
                      size="small"
                      pagination={false}
                      dataSource={provider.models}
                      scroll={{ x: 560 }}
                      columns={[
                        {
                          title: '模型',
                          render: (_, r) => {
                            const test = testStates[r.id];
                            return (
                              <Flex vertical gap={4}>
                                <Space size={6} wrap>
                                  <strong className="hub-long-text">{r.name}</strong>
                                  {r.isDefault && <Tag color="blue" icon={ACTION_ICONS.starFilled}>默认</Tag>}
                                  {r.vision ? <Tag color="green">视觉</Tag> : <Tag>纯文本</Tag>}
                                </Space>
                                {test && (
                                  <Typography.Text
                                    type={test.status === 'error' ? 'danger' : test.status === 'ok' ? 'success' : 'secondary'}
                                    style={{ fontSize: 12 }}
                                    className="hub-long-text"
                                  >
                                    {test.status === 'testing'
                                      ? '正在测试…'
                                      : test.status === 'ok'
                                        ? `连通成功（${formatDuration(test.latencyMs)}）：${test.message}`
                                        : `测试失败${test.latencyMs !== undefined ? `（${formatDuration(test.latencyMs)}）` : ''}：${test.message}`}
                                  </Typography.Text>
                                )}
                              </Flex>
                            );
                          },
                        },
                        {
                          title: '模型 ID / 参数',
                          render: (_, r) => (
                            <Flex vertical gap={2}>
                              <Typography.Text code className="hub-long-text" style={{ fontSize: 12 }}>
                                {r.model}
                              </Typography.Text>
                              <MetaText value={`上下文 ${r.contextWindow || 65536} · max_tokens ${r.maxTokens && r.maxTokens > 0 ? r.maxTokens : '默认'}`} />
                            </Flex>
                          ),
                        },
                        {
                          title: '更新时间',
                          width: 150,
                          dataIndex: 'updatedAt',
                          render: (v: string) => <MetaText value={displayTime(v)} />,
                        },
                        {
                          title: '操作',
                          fixed: 'right',
                          width: 210,
                          render: (_, r) => (
                            <Space size={4}>
                              <Button
                                size="small"
                                type="link"
                                icon={<TestIcon />}
                                loading={testStates[r.id]?.status === 'testing'}
                                onClick={() => void handleTest(r)}
                              >
                                测试
                              </Button>
                              <Button
                                size="small"
                                type="link"
                                icon={<EditIcon />}
                                onClick={() => openModelDrawer(provider, r)}
                              >
                                编辑
                              </Button>
                              <Dropdown
                                trigger={['click']}
                                menu={{
                                  items: [
                                    ...(!r.isDefault
                                      ? [
                                          {
                                            key: 'default',
                                            label: '设为默认',
                                            disabled: switchingDefaultId === r.id,
                                            onClick: () => void handleSetDefault(r),
                                          },
                                        ]
                                      : []),
                                    {
                                      key: 'delete',
                                      label: '删除',
                                      danger: true,
                                      onClick: () => confirmDeleteModel(r),
                                    },
                                  ],
                                }}
                              >
                                <Button size="small" type="link">更多 <MenuIcon /></Button>
                              </Dropdown>
                            </Space>
                          ),
                        },
                      ]}
                    />
                  )}
                </Card>
              ))
            )}
          </Flex>
        )}
      </Card>
            ),
          },
          {
            key: 'search',
            label: (
              <Space size={6}>
                <GlobalOutlined />
                <span>联网搜索</span>
              </Space>
            ),
            children: (
      <Card
        loading={searchLoading && !searchCfg}
        title={
          <Space size={8}>
            <GlobalOutlined />
            <span>联网搜索渠道</span>
          </Space>
        }
        extra={
          <Space>
            <Button
              size="small"
              icon={<TestIcon />}
              loading={searchTesting}
              onClick={() => void handleTestSearchConfig()}
            >
              测试搜索
            </Button>
            <Button
              size="small"
              type="primary"
              loading={searchSaving}
              onClick={() => void handleSaveSearchConfig()}
            >
              保存搜索配置
            </Button>
          </Space>
        }
      >
        <Flex vertical gap={16}>
          <div>
            <Typography.Text strong style={{ display: 'block', marginBottom: 8 }}>
              渠道开关与优先级（按从上到下顺序依次尝试）
            </Typography.Text>
            <Flex vertical gap={8}>
              {[...searchOrder, ...ALL_SEARCH_ENGINES.filter((e) => !searchOrder.includes(e))].map((engine) => {
                const enabledIdx = searchOrder.indexOf(engine);
                const enabled = enabledIdx >= 0;
                const meta = SEARCH_ENGINE_META[engine];
                const st = searchTestStates[engine];
                return (
                  <Flex
                    key={engine}
                    align="center"
                    justify="space-between"
                    gap={12}
                    style={{
                      padding: '8px 12px',
                      borderRadius: 8,
                      border: '1px solid var(--ant-color-border-secondary, #f0f0f0)',
                      opacity: enabled ? 1 : 0.65,
                    }}
                  >
                    <Flex align="center" gap={10} style={{ minWidth: 0, flex: 1 }}>
                      <Switch
                        size="small"
                        checked={enabled}
                        onChange={(checked) => toggleSearchEngine(engine, checked)}
                      />
                      <div style={{ minWidth: 0 }}>
                        <Space size={6}>
                          <Typography.Text strong>{meta.label}</Typography.Text>
                          {enabled && <Tag color="blue" style={{ marginInlineEnd: 0 }}>#{enabledIdx + 1}</Tag>}
                          {st?.status === 'testing' && (
                            <Tooltip title="正在测试…">
                              <LoadingOutlined style={{ color: 'var(--ant-color-primary, #176953)' }} />
                            </Tooltip>
                          )}
                          {st?.status === 'ok' && (
                            <Tooltip title={`可用${st.latencyMs != null ? ` · ${formatDuration(st.latencyMs)}` : ''}${st.count ? ` · ${st.count} 条结果` : ''}`}>
                              <CheckCircleFilled style={{ color: 'var(--ant-color-success, #52c41a)' }} />
                            </Tooltip>
                          )}
                          {st?.status === 'error' && (
                            <Tooltip title={sanitizeSensitiveText(st.error || '测试失败')}>
                              <CloseCircleFilled style={{ color: 'var(--ant-color-error, #ff4d4f)' }} />
                            </Tooltip>
                          )}
                        </Space>
                        <div>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                            {meta.desc}
                          </Typography.Text>
                        </div>
                      </div>
                    </Flex>
                    {enabled && (
                      <Space size={4}>
                        <Button
                          size="small"
                          type="text"
                          aria-label={`上移 ${meta.label}`}
                          icon={<ArrowUpOutlined />}
                          disabled={enabledIdx === 0}
                          onClick={() => moveSearchEngine(engine, -1)}
                        />
                        <Button
                          size="small"
                          type="text"
                          aria-label={`下移 ${meta.label}`}
                          icon={<ArrowDownOutlined />}
                          disabled={enabledIdx === searchOrder.length - 1}
                          onClick={() => moveSearchEngine(engine, 1)}
                        />
                      </Space>
                    )}
                  </Flex>
                );
              })}
            </Flex>
          </div>

          <Flex gap={16} wrap>
            <div style={{ flex: '1 1 260px', minWidth: 240 }}>
              <Typography.Text strong style={{ display: 'block', marginBottom: 6 }}>
                Tavily API Key
              </Typography.Text>
              <Input.Password
                value={tavilyKeyInput}
                disabled={clearTavilyKey}
                autoComplete="new-password"
                placeholder={
                  searchCfg?.hasTavilyApiKey
                    ? `已保存（${searchCfg.tavilyApiKeyHint}），留空保持不变`
                    : searchCfg?.tavilyFromEnv
                      ? '当前使用环境变量 TAVILY_API_KEY，输入可覆盖'
                      : 'tvly-...'
                }
                onChange={(e) => setTavilyKeyInput(e.target.value)}
              />
              {searchCfg?.hasTavilyApiKey && (
                <div style={{ marginTop: 6 }}>
                  <Checkbox
                    checked={clearTavilyKey}
                    onChange={(e) => {
                      setClearTavilyKey(e.target.checked);
                      if (e.target.checked) setTavilyKeyInput('');
                    }}
                  >
                    清除已保存的 Tavily API Key
                  </Checkbox>
                </div>
              )}
            </div>

            <div style={{ flex: '1 1 260px', minWidth: 240 }}>
              <Typography.Text strong style={{ display: 'block', marginBottom: 6 }}>
                SearXNG 服务地址
              </Typography.Text>
              <Input
                value={searxngUrlInput}
                allowClear
                placeholder={
                  searchCfg?.searxngFromEnv
                    ? `环境变量：${searchCfg.searxngEnvUrl || '已设置 SEARXNG_URL'}`
                    : 'http://searxng:8080'
                }
                onChange={(e) => setSearxngUrlInput(e.target.value)}
              />
              <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 4 }}>
                需在 SearXNG 中启用 JSON 输出格式（format=json）
              </Typography.Text>
            </div>
          </Flex>
        </Flex>
      </Card>
            ),
          },
          {
            key: 'sandbox',
            label: (
              <Space size={6}>
                <CodeOutlined />
                <span>沙箱环境</span>
              </Space>
            ),
            children: (
      <Card
        loading={sandboxLoading && !sandboxCfg}
        title={
          <Space size={8}>
            <CodeOutlined />
            <span>代码与命令沙箱（AIO Sandbox）</span>
            {sandboxTestState?.status === 'testing' && (
              <Tooltip title="正在测试连通性…">
                <LoadingOutlined style={{ color: 'var(--ant-color-primary, #176953)' }} />
              </Tooltip>
            )}
            {sandboxTestState?.status === 'ok' && (
              <Tooltip title={`连通正常${sandboxTestState.latencyMs != null ? ` · ${formatDuration(sandboxTestState.latencyMs)}` : ''}${sandboxTestState.homeDir ? ` · ${sandboxTestState.homeDir}` : ''}`}>
                <CheckCircleFilled style={{ color: 'var(--ant-color-success, #52c41a)' }} />
              </Tooltip>
            )}
            {sandboxTestState?.status === 'error' && (
              <Tooltip title={sanitizeSensitiveText(sandboxTestState.error || '测试失败')}>
                <CloseCircleFilled style={{ color: 'var(--ant-color-error, #ff4d4f)' }} />
              </Tooltip>
            )}
          </Space>
        }
        extra={
          <Space>
            <Button
              size="small"
              icon={<TestIcon />}
              loading={sandboxTesting}
              onClick={() => void handleTestSandboxConfig()}
            >
              测试连通性
            </Button>
            <Button
              size="small"
              type="primary"
              loading={sandboxSaving}
              onClick={() => void handleSaveSandboxConfig()}
            >
              保存沙箱配置
            </Button>
          </Space>
        }
      >
        <Flex vertical gap={14}>
          <Flex align="center" justify="space-between" gap={12}>
            <div>
              <Typography.Text strong>启用隔离沙箱执行</Typography.Text>
              <div>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  允许 AI 在独立的 AIO Sandbox 容器中执行 Python/Node/Shell 脚本与读写文件；请仅绑定内网或 127.0.0.1，勿将 8080 端口暴露公网。
                </Typography.Text>
              </div>
            </div>
            <Switch checked={sandboxEnabled} onChange={setSandboxEnabled} />
          </Flex>

          <Flex gap={16} wrap>
            <div style={{ flex: '1 1 260px', minWidth: 240 }}>
              <Typography.Text strong style={{ display: 'block', marginBottom: 6 }}>
                沙箱服务地址
              </Typography.Text>
              <Input
                value={sandboxUrlInput}
                allowClear
                placeholder={
                  sandboxCfg?.urlFromEnv
                    ? `环境变量：${sandboxCfg.envBaseUrl || '已设置 AUTOHUB_SANDBOX_URL'}`
                    : sandboxCfg?.autoDetected && sandboxCfg.detectedUrl
                      ? `已自动识别：${sandboxCfg.detectedUrl}（留空直接使用）`
                      : '留空自动识别 http://sandbox:8080 或 http://127.0.0.1:18080'
                }
                onChange={(e) => setSandboxUrlInput(e.target.value)}
              />
              <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 4 }}>
                {sandboxCfg?.autoDetected && sandboxCfg.detectedUrl
                  ? `已自动发现运行中的沙箱（${sandboxCfg.detectedUrl}），无需手动填写`
                  : 'Docker Compose 同网段或本机 18080 端口启动后将自动识别，也可手动覆盖'}
              </Typography.Text>
            </div>

            <div style={{ flex: '1 1 260px', minWidth: 240 }}>
              <Typography.Text strong style={{ display: 'block', marginBottom: 6 }}>
                沙箱 API Key（可选）
              </Typography.Text>
              <Input.Password
                value={sandboxKeyInput}
                disabled={clearSandboxKey}
                autoComplete="new-password"
                placeholder={
                  sandboxCfg?.hasApiKey
                    ? `已保存（${sandboxCfg.apiKeyHint}），留空保持不变`
                    : sandboxCfg?.keyFromEnv
                      ? '当前使用环境变量 AUTOHUB_SANDBOX_API_KEY，输入可覆盖'
                      : '内网部署可留空'
                }
                onChange={(e) => setSandboxKeyInput(e.target.value)}
              />
              {sandboxCfg?.hasApiKey && (
                <div style={{ marginTop: 6 }}>
                  <Checkbox
                    checked={clearSandboxKey}
                    onChange={(e) => {
                      setClearSandboxKey(e.target.checked);
                      if (e.target.checked) setSandboxKeyInput('');
                    }}
                  >
                    清除已保存的沙箱 API Key
                  </Checkbox>
                </div>
              )}
            </div>
          </Flex>
        </Flex>
      </Card>
            ),
          },
        ]}
      />

      <Drawer
        open={providerOpen}
        forceRender
        title={editingProvider ? `编辑服务商：${editingProvider.name}` : '添加 AI 服务商'}
        size={560}
        onClose={requestCloseProviderDrawer}
        footer={
          <Flex justify="end">
            <Space>
              <Button onClick={requestCloseProviderDrawer}>取消</Button>
              <Button type="primary" loading={providerSaving} onClick={() => void handleSaveProvider()}>保存</Button>
            </Space>
          </Flex>
        }
      >
        <Flex vertical gap={12}>
          {providerSaveError && <UnifiedErrorPanel error={providerSaveError} onRetry={() => void handleSaveProvider()} />}

          {!editingProvider && (
            <Flex wrap gap={6} align="center">
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>快速预设：</Typography.Text>
              {AI_PROVIDER_PRESETS.map((p) => (
                <Button key={p.key} size="small" onClick={() => applyPreset(p)}>
                  {p.label}
                </Button>
              ))}
            </Flex>
          )}

          <Form
            form={providerForm}
            layout="vertical"
            onValuesChange={(changed) => {
              setProviderDirty(true);
              setProviderManualFields((prev) => {
                const next = new Set(prev);
                for (const key of Object.keys(changed)) next.add(key);
                return next;
              });
            }}
          >
            <Form.Item name="name" label="服务商名称" rules={[{ required: true, whitespace: true, message: '请填写服务商名称' }]}>
              <Input placeholder="例如：通义千问 / OpenAI / DeepSeek" />
            </Form.Item>
            <Form.Item
              name="baseUrl"
              label={<InlineHelp term="Base URL" explanation="OpenAI 兼容接口根地址，服务端会自动拼接 /chat/completions。" />}
              rules={[{ required: true, whitespace: true, message: '请填写有效的 http/https Base URL' }]}
            >
              <Input placeholder="https://dashscope.aliyuncs.com/compatible-mode/v1" />
            </Form.Item>
            <Form.Item
              name="apiKey"
              label="API Key"
              extra={editingProvider?.hasApiKey ? (clearKey ? '保存后将清空密钥' : `已保存（${editingProvider.apiKeyHint}），留空不变`) : undefined}
            >
              <Input.Password
                disabled={clearKey}
                placeholder={editingProvider?.hasApiKey ? '留空保持不变，或输入新密钥' : 'sk-...（免鉴权可留空）'}
                autoComplete="new-password"
              />
            </Form.Item>
            {editingProvider?.hasApiKey && (
              <Form.Item style={{ marginTop: -8 }}>
                <Checkbox
                  checked={clearKey}
                  onChange={(e) => {
                    setClearKey(e.target.checked);
                    setProviderDirty(true);
                    if (e.target.checked) providerForm.setFieldValue('apiKey', '');
                  }}
                >
                  清除已保存的 API Key
                </Checkbox>
              </Form.Item>
            )}

            {!editingProvider ? (
              <Form.List name="models">
                {(fields, { add, remove }) => {
                  const selectedSet = new Set(
                    (watchedProviderModels ?? [])
                      .map((m) => String(m?.model ?? '').trim())
                      .filter(Boolean),
                  );
                  return (
                    <Flex vertical gap={8} style={{ marginTop: 4 }}>
                      <Flex align="center" justify="space-between" gap={8} wrap>
                        <Typography.Text strong>模型列表（可添加多个）</Typography.Text>
                        <Space size={6}>
                          <Button
                            size="small"
                            type="primary"
                            ghost
                            icon={<CloudDownloadOutlined />}
                            loading={fetchingModels}
                            onClick={() =>
                              void handleFetchModels({
                                baseUrl: providerForm.getFieldValue('baseUrl'),
                                apiKey: providerForm.getFieldValue('apiKey'),
                              })
                            }
                          >
                            查询模型列表
                          </Button>
                          <Button
                            size="small"
                            icon={<PlusOutlined />}
                            onClick={() => add({ model: '', name: '', vision: true, contextWindow: undefined, maxTokens: undefined, isDefault: false })}
                          >
                            手动添加
                          </Button>
                        </Space>
                      </Flex>

                      {renderFetchedModelPicker({
                        selectedIds: selectedSet,
                        onToggle: toggleProviderFetchedModel,
                      })}

                      {fields.map(({ key, name, ...restField }) => (
                        <Card
                          key={key}
                          size="small"
                          styles={{ body: { padding: '10px 12px 4px' } }}
                        >
                          <Flex gap={8} align="start">
                            <Form.Item
                              {...restField}
                              name={[name, 'model']}
                              style={{ flex: 2, marginBottom: 8 }}
                              rules={[{ required: true, whitespace: true, message: '请填写模型 ID' }]}
                            >
                              <AutoComplete
                                placeholder="模型 ID（如 qwen-vl-max）"
                                options={fetchedModels.map((id) => ({ value: id }))}
                                filterOption={(inputValue, option) =>
                                  String(option?.value ?? '').toLowerCase().includes(inputValue.toLowerCase())
                                }
                              />
                            </Form.Item>
                            <Form.Item
                              {...restField}
                              name={[name, 'name']}
                              style={{ flex: 1.4, marginBottom: 8 }}
                            >
                              <Input placeholder="显示名（可选）" />
                            </Form.Item>
                            <Form.Item
                              {...restField}
                              name={[name, 'vision']}
                              valuePropName="checked"
                              style={{ marginBottom: 8 }}
                            >
                              <Switch checkedChildren="视觉" unCheckedChildren="文本" />
                            </Form.Item>
                            <Button
                              size="small"
                              type="text"
                              danger
                              aria-label="移除该模型"
                              icon={<DeleteOutlined />}
                              onClick={() => remove(name)}
                            />
                          </Flex>
                        </Card>
                      ))}
                    </Flex>
                  );
                }}
              </Form.List>
            ) : (
              <Flex vertical gap={8} style={{ marginTop: 4 }}>
                <Flex align="center" justify="space-between" gap={8} wrap>
                  <Typography.Text strong>从接口查询并补充模型</Typography.Text>
                  <Button
                    size="small"
                    type="primary"
                    ghost
                    icon={<CloudDownloadOutlined />}
                    loading={fetchingModels}
                    onClick={() =>
                      void handleFetchModels({
                        providerId: editingProvider.id,
                        baseUrl: providerForm.getFieldValue('baseUrl'),
                        apiKey: clearKey ? '' : providerForm.getFieldValue('apiKey'),
                      })
                    }
                  >
                    查询模型列表
                  </Button>
                </Flex>
                {renderFetchedModelPicker({
                  selectedIds: new Set(selectedBatchModels),
                  existingIds: new Set(editingProvider.models.map((m) => m.model)),
                  onToggle: (id, checked) => {
                    setSelectedBatchModels((prev) =>
                      checked ? (prev.includes(id) ? prev : [...prev, id]) : prev.filter((x) => x !== id),
                    );
                    setProviderDirty(true);
                  },
                })}
              </Flex>
            )}
          </Form>
        </Flex>
      </Drawer>

      <Drawer
        open={modelOpen}
        forceRender
        title={
          editingModel
            ? `编辑模型：${editingModel.name}`
            : `添加模型${targetProvider ? ` · ${targetProvider.name}` : ''}`
        }
        size={480}
        onClose={requestCloseModelDrawer}
        footer={
          <Flex justify="end">
            <Space>
              <Button onClick={requestCloseModelDrawer}>取消</Button>
              <Button type="primary" loading={modelSaving} onClick={() => void handleSaveModel()}>
                {!editingModel && selectedBatchModels.length > 0 ? `保存（添加 ${selectedBatchModels.length} 个模型）` : '保存'}
              </Button>
            </Space>
          </Flex>
        }
      >
        <Flex vertical gap={12}>
          {modelSaveError && <UnifiedErrorPanel error={modelSaveError} onRetry={() => void handleSaveModel()} />}

          {targetProvider && (
            <Flex align="center" justify="space-between" gap={8} wrap>
              <Space size={6}>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>所属服务商：</Typography.Text>
                <Tag style={{ marginInlineEnd: 0 }}>{targetProvider.name}</Tag>
              </Space>
              <Button
                size="small"
                type="primary"
                ghost
                icon={<CloudDownloadOutlined />}
                loading={fetchingModels}
                onClick={() => void handleFetchModels({ providerId: targetProvider.id })}
              >
                查询模型列表
              </Button>
            </Flex>
          )}

          {!editingModel && targetProvider && renderFetchedModelPicker({
            selectedIds: new Set(selectedBatchModels),
            existingIds: new Set(targetProvider.models.map((m) => m.model)),
            onToggle: toggleBatchModel,
          })}

          <Form
            form={modelForm}
            layout="vertical"
            onValuesChange={() => setModelDirty(true)}
          >
            <Form.Item
              name="model"
              label={selectedBatchModels.length > 0 ? '手动补充模型 ID（可选）' : '模型 ID'}
              rules={selectedBatchModels.length > 0 ? [] : [{ required: true, whitespace: true, message: '请填写模型 ID' }]}
            >
              <AutoComplete
                placeholder="例如：qwen-vl-max、gpt-4o、deepseek-chat"
                options={fetchedModels.map((id) => ({ value: id }))}
                filterOption={(inputValue, option) =>
                  String(option?.value ?? '').toLowerCase().includes(inputValue.toLowerCase())
                }
              />
            </Form.Item>
            <Form.Item name="name" label="显示名称（可选）">
              <Input placeholder="留空默认使用模型 ID" />
            </Form.Item>
            <Flex gap={24} wrap>
              <Form.Item name="vision" label="视觉输入" valuePropName="checked">
                <Switch checkedChildren="支持" unCheckedChildren="仅文本" />
              </Form.Item>
              <Form.Item name="isDefault" label="设为默认模型" valuePropName="checked">
                <Switch />
              </Form.Item>
            </Flex>

            <Collapse
              size="small"
              items={[
                {
                  key: 'params',
                  label: '高级参数（上下文窗口 / max_tokens）',
                  forceRender: true,
                  children: (
                    <Flex vertical gap={4}>
                      <Form.Item
                        name="contextWindow"
                        label={<InlineHelp term="上下文窗口（Token）" explanation="留空按 65536 估算。" />}
                      >
                        <InputNumber style={{ width: '100%' }} min={4096} max={4000000} step={4096} placeholder="65536" />
                      </Form.Item>
                      <Form.Item
                        name="maxTokens"
                        label={<InlineHelp term="最大输出（max_tokens）" explanation="留空默认 16384，思考模型建议 16384–32768。" />}
                      >
                        <InputNumber style={{ width: '100%' }} min={256} max={262144} step={1024} placeholder="默认 16384" />
                      </Form.Item>
                    </Flex>
                  ),
                },
              ]}
            />
          </Form>
        </Flex>
      </Drawer>
    </Flex>
  );
}
