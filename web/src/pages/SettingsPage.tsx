import { FormEvent, useCallback, useEffect, useState } from 'react'
import { getHealth, getSettings, saveSettings, testConnection, type AppSettings } from '../api'
import { useUi } from '../ui/UiProvider'

type Service = 'prowlarr' | 'jackett' | 'transmission'
type TestState = { busy: boolean; ok?: boolean; message?: string }

const PRESET_CATEGORIES = [
  { code: '3000', label: 'Audio' },
  { code: '3010', label: 'MP3' },
  { code: '3030', label: 'Audiobook' },
  { code: '3040', label: 'Lossless' },
]

function parseCodes(raw: string) {
  return Array.from(new Set(raw.split(',').map((c) => c.trim()).filter(Boolean)))
}

function CategoryPicker({
  value,
  onChange,
  idPrefix,
}: {
  value: string[]
  onChange: (next: string[]) => void
  idPrefix: string
}) {
  const presetCodes = PRESET_CATEGORIES.map((p) => p.code)
  const custom = value.filter((c) => !presetCodes.includes(c)).join(',')
  const toggle = (code: string) =>
    onChange(value.includes(code) ? value.filter((c) => c !== code) : [...value, code])
  return (
    <div className="category-picker">
      <span className="field-label">Music categories</span>
      <div className="category-options">
        {PRESET_CATEGORIES.map((p) => (
          <label key={p.code} className="check">
            <input type="checkbox" checked={value.includes(p.code)} onChange={() => toggle(p.code)} />
            {p.label} <span className="muted">{p.code}</span>
          </label>
        ))}
      </div>
      <input
        id={`${idPrefix}-custom`}
        type="text"
        aria-label="Custom category codes"
        placeholder="Other codes, comma separated"
        value={custom}
        onChange={(e) => onChange([...value.filter((c) => presetCodes.includes(c)), ...parseCodes(e.target.value)])}
      />
      <span className="muted hint">None selected means all categories are searched.</span>
    </div>
  )
}

function StatusLine({ configured, test }: { configured: boolean | undefined; test?: TestState }) {
  if (test?.busy) return <span className="muted">Testing…</span>
  if (test?.message) {
    return <span className={test.ok ? 'status-ok' : 'error'} role="status">{test.ok ? '✓ ' : '✕ '}{test.message}</span>
  }
  return (
    <span className="muted">
      <span className={`dot ${configured ? 'dot-on' : 'dot-off'}`} aria-hidden="true" />
      {configured ? 'Configured' : 'Not configured'}
    </span>
  )
}

export default function SettingsPage() {
  const { toast } = useUi()
  const [settings, setSettings] = useState<AppSettings | null>(null)
  const [health, setHealth] = useState<{ prowlarr: boolean; jackett: boolean; transmission: boolean } | null>(null)
  const [prowlarrUrl, setProwlarrUrl] = useState('')
  const [prowlarrKey, setProwlarrKey] = useState('')
  const [prowlarrCats, setProwlarrCats] = useState<string[]>([])
  const [jackettUrl, setJackettUrl] = useState('')
  const [jackettKey, setJackettKey] = useState('')
  const [jackettCats, setJackettCats] = useState<string[]>([])
  const [txUrl, setTxUrl] = useState('')
  const [txUser, setTxUser] = useState('')
  const [txPass, setTxPass] = useState('')
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [dirty, setDirty] = useState(false)
  const [tests, setTests] = useState<Partial<Record<Service, TestState>>>({})

  const applySettings = useCallback((s: AppSettings) => {
    setSettings(s)
    setProwlarrUrl(s.prowlarr.url)
    setProwlarrCats(s.prowlarr.musicCategories ?? [])
    setJackettUrl(s.jackett.url)
    setJackettCats(s.jackett.musicCategories ?? [])
    setTxUrl(s.transmission.url)
    setTxUser(s.transmission.username)
    setProwlarrKey('')
    setJackettKey('')
    setTxPass('')
    setDirty(false)
  }, [])

  const refreshHealth = useCallback(() => {
    getHealth().then(setHealth).catch(() => setHealth(null))
  }, [])

  useEffect(() => {
    let cancelled = false
    getSettings()
      .then((s) => !cancelled && applySettings(s))
      .catch((err) => toast(err instanceof Error ? err.message : 'Failed to load settings', 'error'))
      .finally(() => !cancelled && setLoading(false))
    refreshHealth()
    return () => {
      cancelled = true
    }
  }, [applySettings, refreshHealth, toast])

  useEffect(() => {
    if (!dirty) return
    const warn = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [dirty])

  const edit = <T,>(setter: (v: T) => void) => (v: T) => {
    setter(v)
    setDirty(true)
    setTests({})
  }

  async function runTest(service: Service) {
    const urlByService = { prowlarr: prowlarrUrl, jackett: jackettUrl, transmission: txUrl }
    if (!urlByService[service].trim()) {
      setTests((t) => ({ ...t, [service]: { busy: false, ok: false, message: 'Enter a URL first' } }))
      return
    }
    setTests((t) => ({ ...t, [service]: { busy: true } }))
    try {
      const res = await testConnection({
        service,
        url: urlByService[service].trim(),
        apiKey: service === 'prowlarr' ? prowlarrKey.trim() : service === 'jackett' ? jackettKey.trim() : undefined,
        username: service === 'transmission' ? txUser.trim() : undefined,
        password: service === 'transmission' ? txPass : undefined,
      })
      setTests((t) => ({ ...t, [service]: { busy: false, ok: res.ok, message: res.message } }))
    } catch (err) {
      setTests((t) => ({
        ...t,
        [service]: { busy: false, ok: false, message: err instanceof Error ? err.message : 'Test failed' },
      }))
    }
  }

  async function onSubmit(e: FormEvent) {
    e.preventDefault()
    if (!prowlarrUrl.trim() && !jackettUrl.trim()) {
      toast('Configure at least one of Prowlarr or Jackett', 'error')
      return
    }
    setSaving(true)
    try {
      const next = await saveSettings({
        prowlarr: {
          url: prowlarrUrl.trim(),
          ...(prowlarrKey.trim() ? { apiKey: prowlarrKey.trim() } : {}),
          musicCategories: prowlarrCats,
        },
        jackett: {
          url: jackettUrl.trim(),
          ...(jackettKey.trim() ? { apiKey: jackettKey.trim() } : {}),
          musicCategories: jackettCats,
        },
        transmission: { url: txUrl.trim(), username: txUser.trim(), ...(txPass ? { password: txPass } : {}) },
      })
      applySettings(next)
      setTests({})
      refreshHealth()
      toast('Settings saved', 'success')
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Save failed', 'error')
    } finally {
      setSaving(false)
    }
  }

  function TestButton({ service }: { service: Service }) {
    return (
      <button type="button" className="btn-secondary" disabled={tests[service]?.busy} onClick={() => void runTest(service)}>
        Test connection
      </button>
    )
  }

  return (
    <div className="page">
      <h1>Settings</h1>
      <p className="muted">
        Changes apply immediately and are saved to <code>{settings?.overridePath ?? 'data/settings.yaml'}</code>.
      </p>
      {loading && <p className="muted">Loading…</p>}

      {!loading && (
        <form className="settings-form" onSubmit={onSubmit}>
          <section className="card settings-card">
            <div className="settings-card-head">
              <h2>Prowlarr</h2>
              <StatusLine configured={health?.prowlarr} test={tests.prowlarr} />
            </div>
            <label>
              URL
              <input type="url" value={prowlarrUrl} onChange={(e) => edit(setProwlarrUrl)(e.target.value)} placeholder="http://prowlarr:9696" />
            </label>
            <label>
              API key
              <input
                type="password"
                value={prowlarrKey}
                onChange={(e) => edit(setProwlarrKey)(e.target.value)}
                placeholder={settings?.prowlarr.apiKeySet ? 'Saved — leave blank to keep' : 'Required when URL is set'}
                autoComplete="off"
              />
            </label>
            <CategoryPicker value={prowlarrCats} onChange={edit(setProwlarrCats)} idPrefix="prowlarr" />
            <TestButton service="prowlarr" />
          </section>

          <section className="card settings-card">
            <div className="settings-card-head">
              <h2>Jackett</h2>
              <StatusLine configured={health?.jackett} test={tests.jackett} />
            </div>
            <label>
              URL
              <input type="url" value={jackettUrl} onChange={(e) => edit(setJackettUrl)(e.target.value)} placeholder="http://jackett:9117" />
            </label>
            <label>
              API key
              <input
                type="password"
                value={jackettKey}
                onChange={(e) => edit(setJackettKey)(e.target.value)}
                placeholder={settings?.jackett.apiKeySet ? 'Saved — leave blank to keep' : 'Required when URL is set'}
                autoComplete="off"
              />
            </label>
            <CategoryPicker value={jackettCats} onChange={edit(setJackettCats)} idPrefix="jackett" />
            <TestButton service="jackett" />
          </section>

          <section className="card settings-card">
            <div className="settings-card-head">
              <h2>Transmission</h2>
              <StatusLine configured={health?.transmission} test={tests.transmission} />
            </div>
            <label>
              RPC URL
              <input type="url" value={txUrl} onChange={(e) => edit(setTxUrl)(e.target.value)} placeholder="http://transmission:9091/transmission/rpc" />
            </label>
            <div className="settings-pair">
              <label>
                Username
                <input type="text" value={txUser} onChange={(e) => edit(setTxUser)(e.target.value)} autoComplete="off" />
              </label>
              <label>
                Password
                <input
                  type="password"
                  value={txPass}
                  onChange={(e) => edit(setTxPass)(e.target.value)}
                  placeholder={settings?.transmission.passwordSet ? 'Saved — leave blank to keep' : 'Optional'}
                  autoComplete="new-password"
                />
              </label>
            </div>
            <TestButton service="transmission" />
          </section>

          <div className="settings-actions">
            <button type="submit" disabled={saving || !dirty}>
              {saving ? 'Saving…' : 'Save settings'}
            </button>
            {dirty && <span className="muted">Unsaved changes</span>}
          </div>
        </form>
      )}
    </div>
  )
}
