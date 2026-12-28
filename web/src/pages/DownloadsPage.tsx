import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import SearchQueryLink from '../components/SearchQueryLink'
import {
  formatBytes,
  formatEta,
  formatSpeed,
  formatWhen,
  listDownloads,
  pauseDownload,
  removeDownload,
  resumeDownload,
  type Download,
} from '../api'
import { useUi } from '../ui/UiProvider'

type Bucket = 'active' | 'done' | 'problem'
type Filter = 'all' | Bucket

function bucketOf(d: Download): Bucket {
  const s = d.status.toLowerCase()
  if (s === 'error' || s === 'missing' || d.error) return 'problem'
  if (d.percentDone >= 100 || s === 'complete' || s.includes('seed')) return 'done'
  return 'active'
}

const FAST_MS = 2000
const SLOW_MS = 10000

export default function DownloadsPage() {
  const { toast, confirm, confirmWithOption } = useUi()
  const [rows, setRows] = useState<Download[]>([])
  const [error, setError] = useState<string | null>(null)
  const [loaded, setLoaded] = useState(false)
  const [filterText, setFilterText] = useState('')
  const [filter, setFilter] = useState<Filter>('all')
  const [busyId, setBusyId] = useState<number | null>(null)
  const timer = useRef<number | undefined>(undefined)
  const seen = useRef<Map<number, string>>(new Map())

  const refresh = useCallback(async () => {
    try {
      const data = await listDownloads()
      const list = data.downloads ?? []
      for (const d of list) {
        const prev = seen.current.get(d.id)
        if (prev && prev !== 'complete' && d.status === 'complete') {
          toast(`Finished: ${d.title}`, 'success')
          if ('Notification' in window && Notification.permission === 'granted') {
            new Notification('Download finished', { body: d.title })
          }
        }
        seen.current.set(d.id, d.status)
      }
      setRows(list)
      setError(null)
      return list
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load downloads')
      return null
    } finally {
      setLoaded(true)
    }
  }, [toast])

  useEffect(() => {
    let stopped = false
    const tick = async () => {
      if (stopped) return
      let delay = SLOW_MS
      if (!document.hidden) {
        const list = await refresh()
        if (list?.some((d) => bucketOf(d) === 'active' && d.status !== 'paused')) delay = FAST_MS
      }
      if (!stopped) timer.current = window.setTimeout(tick, delay)
    }
    void tick()
    const onVisible = () => {
      if (!document.hidden) {
        window.clearTimeout(timer.current)
        void tick()
      }
    }
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      stopped = true
      window.clearTimeout(timer.current)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [refresh])

  const counts = useMemo(() => {
    const c = { all: rows.length, active: 0, done: 0, problem: 0 }
    for (const d of rows) c[bucketOf(d)]++
    return c
  }, [rows])

  const groups = useMemo(() => {
    const text = filterText.trim().toLowerCase()
    const match = (d: Download) =>
      (filter === 'all' || bucketOf(d) === filter) &&
      (!text || `${d.title} ${d.query ?? ''} ${d.indexer ?? ''}`.toLowerCase().includes(text))
    const list = rows.filter(match)
    return [
      { key: 'problem' as const, label: 'Needs attention', items: list.filter((d) => bucketOf(d) === 'problem') },
      { key: 'active' as const, label: 'In progress', items: list.filter((d) => bucketOf(d) === 'active') },
      { key: 'done' as const, label: 'Finished', items: list.filter((d) => bucketOf(d) === 'done') },
    ].filter((g) => g.items.length > 0)
  }, [rows, filter, filterText])

  async function act(d: Download, fn: () => Promise<unknown>, okMsg: string) {
    setBusyId(d.id)
    try {
      await fn()
      toast(okMsg, 'success')
      await refresh()
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Action failed', 'error')
    } finally {
      setBusyId(null)
    }
  }

  async function onRemove(d: Download) {
    const missing = d.status === 'missing'
    const { ok, checked } = await confirmWithOption({
      title: missing ? 'Clear missing download?' : 'Remove download?',
      message: missing
        ? `“${d.title}” is no longer in Transmission. It will be removed from this list.`
        : `“${d.title}” will be removed from the queue.`,
      optionLabel: missing ? undefined : 'Also delete downloaded files',
      confirmLabel: 'Remove',
      danger: true,
    })
    if (ok) await act(d, () => removeDownload(d.id, checked), 'Removed')
  }

  async function bulk(label: string, targets: Download[], fn: (d: Download) => Promise<unknown>) {
    if (targets.length === 0) return
    const res = await Promise.allSettled(targets.map(fn))
    const failed = res.filter((r) => r.status === 'rejected').length
    toast(failed ? `${label}: ${targets.length - failed} done, ${failed} failed` : `${label}: ${targets.length} done`, failed ? 'error' : 'success')
    await refresh()
  }

  async function clearFinished() {
    const targets = rows.filter((d) => bucketOf(d) === 'done')
    if (targets.length === 0) return
    const ok = await confirm({
      title: 'Clear finished downloads?',
      message: `${targets.length} finished download${targets.length === 1 ? '' : 's'} will be removed from the list. Files are kept.`,
      confirmLabel: 'Clear',
    })
    if (ok) await bulk('Cleared', targets, (d) => removeDownload(d.id, false))
  }

  const pausable = rows.filter((d) => d.live && bucketOf(d) === 'active' && d.status !== 'paused')
  const resumable = rows.filter((d) => d.live && d.status === 'paused')
  const finishedCount = counts.done

  const tabs: { id: Filter; label: string }[] = [
    { id: 'all', label: 'All' },
    { id: 'active', label: 'In progress' },
    { id: 'done', label: 'Finished' },
    { id: 'problem', label: 'Errors' },
  ]

  return (
    <div className="page">
      <h1>Downloads</h1>

      <div className="downloads-toolbar">
        <div className="tabs" role="tablist" aria-label="Download status">
          {tabs.map((t) => (
            <button
              key={t.id}
              type="button"
              role="tab"
              aria-selected={filter === t.id}
              className={`tab${filter === t.id ? ' is-active' : ''}`}
              onClick={() => setFilter(t.id)}
            >
              {t.label} <span className="tab-count">{counts[t.id]}</span>
            </button>
          ))}
        </div>
        <input
          type="search"
          className="downloads-filter"
          value={filterText}
          onChange={(e) => setFilterText(e.target.value)}
          placeholder="Filter by title, search or indexer…"
          aria-label="Filter downloads"
        />
      </div>

      {(pausable.length > 0 || resumable.length > 0 || finishedCount > 0) && (
        <div className="bulk-actions">
          {pausable.length > 0 && (
            <button type="button" className="btn-secondary" onClick={() => void bulk('Paused', pausable, (d) => pauseDownload(d.id))}>
              Pause all ({pausable.length})
            </button>
          )}
          {resumable.length > 0 && (
            <button type="button" className="btn-secondary" onClick={() => void bulk('Resumed', resumable, (d) => resumeDownload(d.id))}>
              Resume all ({resumable.length})
            </button>
          )}
          {finishedCount > 0 && (
            <button type="button" className="btn-secondary" onClick={() => void clearFinished()}>
              Clear finished ({finishedCount})
            </button>
          )}
          {'Notification' in window && Notification.permission === 'default' && (
            <button type="button" className="text-btn" onClick={() => void Notification.requestPermission()}>
              Enable completion notifications
            </button>
          )}
        </div>
      )}

      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}

      {groups.map((g) => (
        <section key={g.key} className="download-group">
          <h2 className="group-title">
            {g.label} <span className="muted">({g.items.length})</span>
          </h2>
          <ul className="list">
            {g.items.map((d) => {
              const paused = d.status === 'paused'
              const finished = bucketOf(d) === 'done'
              return (
                <li key={d.id} className="row download-row">
                  <div className="result-meta">
                    <strong>{d.title}</strong>
                    {d.query && (
                      <span className="muted">
                        From search: <SearchQueryLink query={d.query} />
                      </span>
                    )}
                    <div
                      className={`progress-track${paused ? ' is-paused' : ''}${d.error ? ' is-error' : ''}`}
                      role="progressbar"
                      aria-label={`${d.title} progress`}
                      aria-valuenow={Math.round(d.percentDone)}
                      aria-valuemin={0}
                      aria-valuemax={100}
                    >
                      <div className="progress-fill" style={{ width: `${Math.min(100, Math.max(0, d.percentDone))}%` }} />
                    </div>
                    <span className="muted download-stats">
                      {d.percentDone.toFixed(1)}%
                      {d.sizeWhenDone ? ` of ${formatBytes(d.sizeWhenDone)}` : ''}
                      {' · '}
                      {d.status === 'missing' ? 'Missing' : d.status === 'preparing' ? 'Preparing: fetching file list…' : paused ? 'Paused' : finished ? 'Complete' : `${formatSpeed(d.rateDownload)} · ETA ${formatEta(d.eta)}`}
                      {d.peersConnected ? ` · ${d.peersConnected} peers` : ''}
                      {d.indexer ? ` · ${d.indexer}` : ''}
                    </span>
                    {d.error && <span className="error">{d.error}</span>}
                    {d.status === 'missing' && (
                      <span className="error">Missing from Transmission (removed there?). Last update {formatWhen(d.updatedAt)}.</span>
                    )}
                  </div>
                  <div className="row-actions">
                    {d.live && d.status === 'error' && (
                      <button type="button" className="btn-secondary" disabled={busyId === d.id} onClick={() => void act(d, () => resumeDownload(d.id), 'Retrying')}>
                        Retry
                      </button>
                    )}
                    {d.live && !finished && d.status !== 'error' &&
                      (paused ? (
                        <button type="button" className="btn-secondary" disabled={busyId === d.id} onClick={() => void act(d, () => resumeDownload(d.id), 'Resumed')}>
                          Resume
                        </button>
                      ) : (
                        <button type="button" className="btn-secondary" disabled={busyId === d.id} onClick={() => void act(d, () => pauseDownload(d.id), 'Paused')}>
                          Pause
                        </button>
                      ))}
                    <button type="button" className="btn-secondary" disabled={busyId === d.id} onClick={() => void onRemove(d)}>
                      {d.status === 'missing' ? 'Clear' : 'Remove'}
                    </button>
                  </div>
                </li>
              )
            })}
          </ul>
        </section>
      ))}

      {loaded && rows.length === 0 && !error && (
        <div className="empty-state">
          <strong>No downloads yet</strong>
          <p className="muted">
            Queue one from <Link to="/">Search</Link>. Progress appears here live.
          </p>
        </div>
      )}
      {rows.length > 0 && groups.length === 0 && <p className="muted">No downloads match your filters.</p>}
    </div>
  )
}
