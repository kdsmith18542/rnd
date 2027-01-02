import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  Check,
  Eye,
  EyeOff,
  Gauge,
  KeyRound,
  Loader2,
  RefreshCw,
  X,
} from 'lucide-react';
import { api, errorMessage } from '../api';
import type { ModelInfo, ProviderUsage, PublicConfig } from '../types';
import { providerLabel } from '../utils';

interface Props {
  config: PublicConfig;
  models: ModelInfo[];
  onClose: () => void;
  onSaved: (cfg: PublicConfig) => void | Promise<void>;
}

type KeyField = 'opencode' | 'openrouter' | 'mimo' | 's2' | 'openalex';

const MIMO_PRESETS: { label: string; url: string }[] = [
  { label: 'Singapore (sgp)', url: 'https://token-plan-sgp.xiaomimimo.com/v1' },
  { label: 'Europe (ams)', url: 'https://token-plan-ams.xiaomimimo.com/v1' },
  { label: 'China (cn)', url: 'https://token-plan-cn.xiaomimimo.com/v1' },
];

function KeyInput({
  value,
  onChange,
  placeholder,
  isSet,
  hint,
  show,
  onToggleShow,
  onRemove,
}: {
  value: string;
  onChange: (v: string) => void;
  placeholder: string;
  isSet: boolean;
  hint?: string;
  show: boolean;
  onToggleShow: () => void;
  onRemove: () => void;
}) {
  return (
    <div className="key-row">
      <div className="key-input-wrap">
        <input
          className="input mono"
          type={show ? 'text' : 'password'}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          placeholder={isSet ? `Saved (${hint || '••••'}) — type to replace` : placeholder}
          autoComplete="off"
          spellCheck={false}
        />
        <button type="button" className="icon-btn key-eye" onClick={onToggleShow} title={show ? 'Hide' : 'Show'}>
          {show ? <EyeOff size={14} /> : <Eye size={14} />}
        </button>
      </div>
      {isSet || value ? (
        <button type="button" className="btn btn-ghost btn-sm danger-text" onClick={onRemove} title="Remove saved key">
          Remove
        </button>
      ) : null}
    </div>
  );
}

function UsageBar({ percent, status }: { percent: number; status?: string }) {
  const p = Math.max(0, Math.min(100, percent || 0));
  const cls = status === 'rate-limited' || p >= 100 ? 'bar-red' : p >= 80 ? 'bar-amber' : 'bar-green';
  return (
    <div className="usage-bar">
      <div className={`usage-bar-fill ${cls}`} style={{ width: `${p}%` }} />
    </div>
  );
}

export default function SettingsView({ config, models, onClose, onSaved }: Props) {
  const [keys, setKeys] = useState<Record<KeyField, string>>({ opencode: '', openrouter: '', mimo: '', s2: '', openalex: '' });
  const [touched, setTouched] = useState<Record<KeyField, boolean>>({ opencode: false, openrouter: false, mimo: false, s2: false, openalex: false });
  const [show, setShow] = useState<Record<KeyField, boolean>>({ opencode: false, openrouter: false, mimo: false, s2: false, openalex: false });

  const [openalexEmail, setOpenalexEmail] = useState(config.openalex_email);
  const [opencodeBase, setOpencodeBase] = useState(config.opencode_base_url);
  const [openrouterBase, setOpenrouterBase] = useState(config.openrouter_base_url);
  const [mimoBase, setMimoBase] = useState(config.mimo_base_url);
  const [mimoModels, setMimoModels] = useState((config.mimo_models || []).join(', '));
  const [defaultModel, setDefaultModel] = useState(config.default_model || '');
  const [fallbackModels, setFallbackModels] = useState((config.fallback_models || []).join(', '));
  const [maxRunTokens, setMaxRunTokens] = useState(config.max_run_tokens ? String(config.max_run_tokens) : '');
  const [maxRunCost, setMaxRunCost] = useState(config.max_run_cost ? String(config.max_run_cost) : '');
  const [enableMock, setEnableMock] = useState(config.enable_mock);

  const [saving, setSaving] = useState(false);
  const [formError, setFormError] = useState('');
  const [savedFlash, setSavedFlash] = useState(false);

  const [usage, setUsage] = useState<ProviderUsage[]>([]);
  const [usageLoading, setUsageLoading] = useState(false);

  // Keep non-secret fields in sync when the saved config changes.
  useEffect(() => {
    setOpenalexEmail(config.openalex_email);
    setOpencodeBase(config.opencode_base_url);
    setOpenrouterBase(config.openrouter_base_url);
    setMimoBase(config.mimo_base_url);
    setMimoModels((config.mimo_models || []).join(', '));
    setDefaultModel(config.default_model || '');
    setFallbackModels((config.fallback_models || []).join(', '));
    setMaxRunTokens(config.max_run_tokens ? String(config.max_run_tokens) : '');
    setMaxRunCost(config.max_run_cost ? String(config.max_run_cost) : '');
    setEnableMock(config.enable_mock);
  }, [config]);

  const loadUsage = useCallback(async () => {
    setUsageLoading(true);
    try {
      const res = await api<{ providers: ProviderUsage[] }>('/api/usage');
      setUsage(res.providers || []);
    } catch {
      setUsage([]);
    } finally {
      setUsageLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadUsage();
  }, [loadUsage]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);

  useEffect(() => {
    if (!savedFlash) return;
    const t = window.setTimeout(() => setSavedFlash(false), 2500);
    return () => window.clearTimeout(t);
  }, [savedFlash]);

  function setKey(field: KeyField, value: string) {
    setKeys((prev) => ({ ...prev, [field]: value }));
    setTouched((prev) => ({ ...prev, [field]: true }));
  }

  function removeKey(field: KeyField) {
    setKeys((prev) => ({ ...prev, [field]: '' }));
    setTouched((prev) => ({ ...prev, [field]: true }));
  }

  const modelGroups = useMemo(() => {
    const groups: { provider: string; models: ModelInfo[] }[] = [];
    const index = new Map<string, number>();
    for (const m of models) {
      let i = index.get(m.provider);
      if (i === undefined) {
        i = groups.length;
        index.set(m.provider, i);
        groups.push({ provider: m.provider, models: [] });
      }
      groups[i].models.push(m);
    }
    if (defaultModel && !models.some((m) => m.ref === defaultModel)) {
      groups.unshift({ provider: 'unavailable', models: [{ ref: defaultModel, provider: '', id: defaultModel, name: `${defaultModel} (unavailable)` }] });
    }
    return groups;
  }, [models, defaultModel]);

  async function save() {
    setFormError('');
    const payload: Record<string, unknown> = {};
    if (touched.opencode) payload.opencode_api_key = keys.opencode.trim();
    if (touched.openrouter) payload.openrouter_api_key = keys.openrouter.trim();
    if (touched.mimo) payload.mimo_api_key = keys.mimo.trim();
    if (touched.openalex) payload.openalex_api_key = keys.openalex.trim();
    if (touched.s2) payload.semantic_scholar_api_key = keys.s2.trim();

    const norm = (s: string) => s.trim().replace(/\/+$/, '');
    if (openalexEmail.trim() !== config.openalex_email) payload.openalex_email = openalexEmail.trim();
    if (norm(opencodeBase) !== config.opencode_base_url) payload.opencode_base_url = norm(opencodeBase);
    if (norm(openrouterBase) !== config.openrouter_base_url) payload.openrouter_base_url = norm(openrouterBase);
    if (norm(mimoBase) !== config.mimo_base_url) payload.mimo_base_url = norm(mimoBase);
    const list = mimoModels.split(',').map((s) => s.trim()).filter(Boolean);
    if (list.join(',') !== (config.mimo_models || []).join(',')) payload.mimo_models = list;
    if ((defaultModel || '') !== (config.default_model || '')) payload.default_model = defaultModel || '';
    const fallbackList = fallbackModels.split(',').map((s) => s.trim()).filter(Boolean);
    if (fallbackList.join(',') !== (config.fallback_models || []).join(',')) payload.fallback_models = fallbackList;
    const tokensNum = maxRunTokens.trim() === '' ? 0 : Number(maxRunTokens);
    if (!Number.isInteger(tokensNum) || tokensNum < 0) {
      setFormError('Token budget per prompt must be a non-negative whole number (or empty for no limit).');
      return;
    }
    const costNum = maxRunCost.trim() === '' ? 0 : Number(maxRunCost);
    if (!Number.isFinite(costNum) || costNum < 0) {
      setFormError('Cost budget per prompt must be a non-negative number (or empty for no limit).');
      return;
    }
    if (tokensNum !== (config.max_run_tokens || 0)) payload.max_run_tokens = tokensNum;
    if (costNum !== (config.max_run_cost || 0)) payload.max_run_cost = costNum;
    if (enableMock !== config.enable_mock) payload.enable_mock = enableMock;

    if (Object.keys(payload).length === 0) {
      setSavedFlash(true);
      return;
    }
    setSaving(true);
    try {
      const updated = await api<PublicConfig>('/api/config', { method: 'PUT', body: payload });
      setKeys({ opencode: '', openrouter: '', mimo: '', s2: '', openalex: '' });
      setTouched({ opencode: false, openrouter: false, mimo: false, s2: false, openalex: false });
      await onSaved(updated);
      setSavedFlash(true);
      window.setTimeout(() => void loadUsage(), 400);
    } catch (e) {
      setFormError(errorMessage(e));
    } finally {
      setSaving(false);
    }
  }

  const noChanges =
    !touched.opencode &&
    !touched.openrouter &&
    !touched.mimo &&
    !touched.s2 &&
    !touched.openalex &&
    openalexEmail.trim() === config.openalex_email &&
    opencodeBase.trim().replace(/\/+$/, '') === config.opencode_base_url &&
    openrouterBase.trim().replace(/\/+$/, '') === config.openrouter_base_url &&
    mimoBase.trim().replace(/\/+$/, '') === config.mimo_base_url &&
    mimoModels.split(',').map((s) => s.trim()).filter(Boolean).join(',') === (config.mimo_models || []).join(',') &&
    (defaultModel || '') === (config.default_model || '') &&
    fallbackModels.split(',').map((s) => s.trim()).filter(Boolean).join(',') === (config.fallback_models || []).join(',') &&
    (maxRunTokens.trim() === '' ? 0 : Number(maxRunTokens)) === (config.max_run_tokens || 0) &&
    (maxRunCost.trim() === '' ? 0 : Number(maxRunCost)) === (config.max_run_cost || 0) &&
    enableMock === config.enable_mock;

  return (
    <div className="modal-backdrop" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose(); }}>
      <div className="modal" role="dialog" aria-modal="true" aria-label="Settings">
        <div className="modal-head">
          <div>
            <h2>Settings</h2>
            <p>Cloud providers for the R&amp;D analyst, research sources and usage limits. Keys are stored in your local config file (mode 0600).</p>
          </div>
          <button className="icon-btn" onClick={onClose} title="Close"><X size={18} /></button>
        </div>

        <div className="modal-body">
          {formError ? <div className="notice notice-error"><AlertTriangle size={15} /> <div>{formError}</div></div> : null}

          <section className="settings-section">
            <h3><KeyRound size={15} /> Cloud providers</h3>
            <p className="section-desc">The built-in analyst calls these OpenAI-compatible APIs directly from rnd. Bring whichever keys or subscriptions you have; configure one or several.</p>

            <div className="provider-card">
              <div className="provider-card-head">
                <div className="provider-name">OpenCode Go</div>
                <span className={`badge ${config.opencode_api_key_set ? 'badge-ok' : 'badge-muted'}`}>{config.opencode_api_key_set ? 'Key saved' : 'Not configured'}</span>
              </div>
              <p className="provider-desc">Subscription models curated by OpenCode (Kimi, GLM, DeepSeek, Qwen, MiMo, …) with 5-hour, weekly and monthly limits. Create a personal API key in the OpenCode Console.</p>
              <KeyInput value={keys.opencode} onChange={(v) => setKey('opencode', v)} placeholder="OpenCode Go API key" isSet={config.opencode_api_key_set} hint={config.opencode_api_key_hint} show={show.opencode} onToggleShow={() => setShow((s) => ({ ...s, opencode: !s.opencode }))} onRemove={() => removeKey('opencode')} />
              <details className="advanced">
                <summary>Advanced endpoint</summary>
                <input className="input mono input-sm" value={opencodeBase} onChange={(e) => setOpencodeBase(e.target.value)} placeholder="https://opencode.ai/inference/go/v1" />
              </details>
            </div>

            <div className="provider-card">
              <div className="provider-card-head">
                <div className="provider-name">OpenRouter</div>
                <span className={`badge ${config.openrouter_api_key_set ? 'badge-ok' : 'badge-muted'}`}>{config.openrouter_api_key_set ? 'Key saved' : 'Not configured'}</span>
              </div>
              <p className="provider-desc">One API key for hundreds of models from many labs, with per-key spend limits and credits. Usage meters are read from your OpenRouter account.</p>
              <KeyInput value={keys.openrouter} onChange={(v) => setKey('openrouter', v)} placeholder="sk-or-v1-…" isSet={config.openrouter_api_key_set} hint={config.openrouter_api_key_hint} show={show.openrouter} onToggleShow={() => setShow((s) => ({ ...s, openrouter: !s.openrouter }))} onRemove={() => removeKey('openrouter')} />
              <details className="advanced">
                <summary>Advanced endpoint</summary>
                <input className="input mono input-sm" value={openrouterBase} onChange={(e) => setOpenrouterBase(e.target.value)} placeholder="https://openrouter.ai/api/v1" />
              </details>
            </div>

            <div className="provider-card">
              <div className="provider-card-head">
                <div className="provider-name">MiMo Token Plan</div>
                <span className={`badge ${config.mimo_api_key_set ? 'badge-ok' : 'badge-muted'}`}>{config.mimo_api_key_set ? 'Key saved' : 'Not configured'}</span>
              </div>
              <p className="provider-desc">Xiaomi MiMo Token Plan (OpenAI-compatible). Use the API key (tp-…) and the cluster base URL shown on your Token Plan page.</p>
              <KeyInput value={keys.mimo} onChange={(v) => setKey('mimo', v)} placeholder="tp-…" isSet={config.mimo_api_key_set} hint={config.mimo_api_key_hint} show={show.mimo} onToggleShow={() => setShow((s) => ({ ...s, mimo: !s.mimo }))} onRemove={() => removeKey('mimo')} />
              <div className="field">
                <span className="field-label">Cluster base URL</span>
                <div className="preset-row">
                  {MIMO_PRESETS.map((p) => (
                    <button key={p.url} type="button" className={`source-chip ${mimoBase.trim().replace(/\/+$/, '') === p.url ? 'on' : ''}`} onClick={() => setMimoBase(p.url)}>
                      {p.label}
                    </button>
                  ))}
                </div>
                <input className="input mono input-sm" value={mimoBase} onChange={(e) => setMimoBase(e.target.value)} placeholder="https://token-plan-sgp.xiaomimimo.com/v1" />
              </div>
              <div className="field">
                <span className="field-label">Extra model IDs (optional, comma-separated)</span>
                <input className="input mono input-sm" value={mimoModels} onChange={(e) => setMimoModels(e.target.value)} placeholder="mimo-v2.6-pro, mimo-v2.6-flash" />
              </div>
            </div>
          </section>

          <section className="settings-section">
            <h3><KeyRound size={15} /> Research sources</h3>
            <p className="section-desc">Free scholarly APIs used by the CLI, MCP server and analyst. arXiv works without a key; free OpenAlex and Semantic Scholar keys make those two reliable.</p>
            <div className="provider-card">
              <div className="provider-card-head">
                <div className="provider-name">Semantic Scholar API key <span className="faint small">(optional, recommended)</span></div>
                <span className={`badge ${config.semantic_scholar_api_key_set ? 'badge-ok' : 'badge-muted'}`}>{config.semantic_scholar_api_key_set ? 'Key saved' : 'Using shared pool'}</span>
              </div>
              <p className="provider-desc">Without a key, S2 requests share a small global rate limit and often return HTTP 429. A free key raises your limit to 1 request/second. Request one at semanticscholar.org/product/api.</p>
              <KeyInput value={keys.s2} onChange={(v) => setKey('s2', v)} placeholder="Semantic Scholar API key" isSet={config.semantic_scholar_api_key_set} hint={config.semantic_scholar_api_key_hint} show={show.s2} onToggleShow={() => setShow((s) => ({ ...s, s2: !s.s2 }))} onRemove={() => removeKey('s2')} />
            </div>
            <div className="provider-card">
              <div className="provider-card-head">
                <div className="provider-name">OpenAlex API key <span className="faint small">(optional, recommended)</span></div>
                <span className={`badge ${config.openalex_api_key_set ? 'badge-ok' : 'badge-muted'}`}>{config.openalex_api_key_set ? 'Key saved' : 'Small keyless budget'}</span>
              </div>
              <p className="provider-desc">OpenAlex replaced its email-based polite pool with free API keys in 2026. Without a key only a small daily budget is available. Get one at openalex.org/settings/api.</p>
              <KeyInput value={keys.openalex} onChange={(v) => setKey('openalex', v)} placeholder="OpenAlex API key" isSet={config.openalex_api_key_set} hint={config.openalex_api_key_hint} show={show.openalex} onToggleShow={() => setShow((s) => ({ ...s, openalex: !s.openalex }))} onRemove={() => removeKey('openalex')} />
            </div>
            <div className="provider-card">
              <div className="provider-card-head">
                <div className="provider-name">Contact email for Unpaywall and Crossref <span className="faint small">(optional)</span></div>
              </div>
              <p className="provider-desc">Sent only to Unpaywall, which requires it, to look up open-access PDFs when a paper has no working PDF link.</p>
              <input className="input" type="email" value={openalexEmail} onChange={(e) => setOpenalexEmail(e.target.value)} placeholder="you@example.com" />
            </div>
          </section>

          <section className="settings-section">
            <h3><Gauge size={15} /> Defaults</h3>
            <div className="field">
              <span className="field-label">Default model for new sessions</span>
              <select className="select" value={defaultModel} onChange={(e) => setDefaultModel(e.target.value)}>
                <option value="">None — choose a model per session</option>
                {modelGroups.map((g) => (
                  <optgroup key={g.provider} label={g.provider === 'unavailable' ? 'Unavailable' : providerLabel(g.provider)}>
                    {g.models.map((m) => (
                      <option key={m.ref} value={m.ref}>{m.name || m.id} ({m.provider})</option>
                    ))}
                  </optgroup>
                ))}
              </select>
            </div>
            <div className="field">
              <span className="field-label">Fallback models</span>
              <input
                className="input mono"
                value={fallbackModels}
                onChange={(e) => setFallbackModels(e.target.value)}
                placeholder="openrouter/anthropic/claude-sonnet-5.5, mimo/mimo-v2.6-pro"
                spellCheck={false}
              />
              <span className="provider-desc">Comma-separated <span className="mono">provider/model</span> references tried in order when the selected model fails before producing output.</span>
            </div>
            <div className="field">
              <span className="field-label">Token budget per prompt <span className="faint">(optional)</span></span>
              <input className="input" type="number" min={0} step={1000} value={maxRunTokens} onChange={(e) => setMaxRunTokens(e.target.value)} placeholder="Unlimited" />
              <span className="provider-desc">Stops a prompt before another model step once total tokens reach this limit.</span>
            </div>
            <div className="field">
              <span className="field-label">Cost budget per prompt (USD) <span className="faint">(optional)</span></span>
              <input className="input" type="number" min={0} step={0.01} value={maxRunCost} onChange={(e) => setMaxRunCost(e.target.value)} placeholder="Unlimited" />
              <span className="provider-desc">Uses provider-reported cost and stops before another step once reached.</span>
            </div>
            <label className="checkbox-row">
              <input type="checkbox" checked={enableMock} onChange={(e) => setEnableMock(e.target.checked)} />
              <span>
                Enable the offline mock provider (<span className="mono">mock/echo</span>, <span className="mono">mock/analyst</span>)
                <span className="faint small"> — for testing the UI and document pipeline without API calls.</span>
              </span>
            </label>
          </section>

          <section className="settings-section">
            <div className="section-head">
              <h3><Gauge size={15} /> Usage &amp; quotas</h3>
              <button className="btn btn-ghost btn-sm" onClick={() => void loadUsage()} disabled={usageLoading}>
                {usageLoading ? <Loader2 size={13} className="spin" /> : <RefreshCw size={13} />} Refresh
              </button>
            </div>
            {usage.length === 0 ? (
              <p className="section-desc">{usageLoading ? 'Loading usage…' : 'No cloud providers configured yet. Save a key above to see quotas here.'}</p>
            ) : (
              <div className="usage-grid">
                {usage.map((u) => (
                  <div key={u.provider} className="usage-card">
                    <div className="usage-card-title">{u.name || providerLabel(u.provider)}</div>
                    {u.error ? <div className="notice notice-error small">{u.error}</div> : null}
                    {(u.meters || []).map((m, i) => (
                      <div key={i} className="usage-meter">
                        <div className="usage-meter-top">
                          <span>{m.label}</span>
                          {m.kind === 'percent' ? <strong>{Math.round(m.percent || 0)}%</strong> : null}
                          {m.kind === 'credits' ? <strong>${(m.used || 0).toFixed(2)} / ${(m.limit || 0).toFixed(2)}</strong> : null}
                        </div>
                        {m.kind === 'percent' ? <UsageBar percent={m.percent || 0} status={m.status} /> : null}
                        {m.kind === 'credits' && m.limit ? <UsageBar percent={((m.used || 0) / m.limit) * 100} /> : null}
                        <div className="usage-meter-sub">
                          {m.detail ? <span>{m.detail}</span> : null}
                          {m.resets_at ? <span>resets {new Date(m.resets_at).toLocaleString()}</span> : null}
                        </div>
                      </div>
                    ))}
                    {u.note ? <div className="usage-note">{u.note}</div> : null}
                  </div>
                ))}
              </div>
            )}
          </section>
        </div>

        <div className="modal-foot">
          <div className="modal-paths">
            <div><span className="faint">config</span> <span className="mono">{config.config_path}</span></div>
            <div><span className="faint">data</span> <span className="mono">{config.data_dir}</span></div>
          </div>
          <div className="modal-actions">
            {savedFlash ? <span className="saved-flash"><Check size={14} /> Saved</span> : null}
            <button className="btn" onClick={onClose}>Close</button>
            <button className="btn btn-primary" onClick={() => void save()} disabled={saving || noChanges}>
              {saving ? <Loader2 size={15} className="spin" /> : <Check size={15} />} Save changes
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
