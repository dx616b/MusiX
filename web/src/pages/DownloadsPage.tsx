import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import SearchQueryLink from '../components/SearchQueryLink'
import {
  formatBytes,
  formatEta,
  formatSpeed,
  formatWhen,
  isAbortError,
  listDownloadFiles,
  listDownloads,
  pauseDownload,
  removeDownload,
  resumeDownload,
  type Download,
  type DownloadFile,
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

function statusLabel(d: Download) {
  switch (d.status) {
    case 'missing':
      return 'Missing'
    case 'preparing':
      return 'Preparing…'
    case 'paused':
      return 'Paused'
    case 'error':
      return 'Error'
    case 'complete':
      return 'Complete'
  }
  return bucketOf(d) === 'done' ? 'Complete' : `${formatSpeed(d.rateDownload)} · ETA ${formatEta(d.eta)}`
}

function ProgressBar({ d }: { d: Download }) {
  return (
    <div
      className={`progress-track${d.status === 'paused' ? ' is-paused' : ''}${d.error || d.status === 'error' || d.status === 'missing' ? ' is-error' : ''}`}
      role="progressbar"
      aria-label={`${d.title} progress`}
      aria-valuenow={Math.round(d.percentDone)}
      aria-valuemin={0}
      aria-valuemax={100}
    >
      <div className="progress-fill" style={{ width: `${Math.min(100, Math.max(0, d.percentDone))}%` }} />
    </div>
  )
}

function FilesPanel({ id, live }: { id: number; live: boolean }) {
  const [files, setFiles] = useState<DownloadFile[] | null>(null)
  const [err, setErr] = useState<string | null>(null)

  useEffect(() => {
    if (!live) {
      setFiles(null)
      return
    }
    const ctrl = new AbortController()
    let timer: number | undefined
    const load = async () => {
      try {
        const res = await listDownloadFiles(id, ctrl.signal)
        setFiles(res.files)
        setErr(null)
      } catch (e) {
        if (isAbortError(e)) return
        setErr(e instanceof Error ? e.message : 'Failed to load files')
      }
      if (!ctrl.signal.aborted) timer = window.setTimeout(() => !document.hidden && void load(), 5000)
    }
    setFiles(null)
    void load()
    return () => {
      ctrl.abort()
      window.clearTimeout(timer)
    }
  }, [id, live])

  if (!live) return <p className="muted">File list is only available while the torrent is in Transmission.</p>
  if (err && !files) return <p className="error">{err}</p>
  if (!files) return <p className="muted">Loading files…</p>
  if (files.length === 0) return <p className="muted">No file list yet (waiting for metadata).</p>

  return (
    <ul className="list file-progress-list">
      {files.map((f) => {
        const pct = f.length > 0 ? Math.min(100, (f.bytesCompleted / f.length) * 100) : 0
        return (
          <li key={f.name} className={`file-progress${f.wanted ? '' : ' is-skipped'}`}>
            <span className="file-path">{f.name}</span>
            <span className="muted file-progress-meta">
              {f.wanted ? `${pct.toFixed(0)}% · ${formatBytes(f.length)}` : `Skipped · ${formatBytes(f.length)}`}
            </span>
            {f.wanted && (
              <div className="progress-track file-progress-bar" aria-hidden="true">
                <div className="progress-fill" style={{ width: `${pct}%` }} />
              </div>
            )}
          </li>
        )
      })}
    </ul>
  )
}

const FAST_MS = 2000
const SLOW_MS = 10000

export default function DownloadsPage() {
  const { toast, confirm, confirmWithOption } = useUi()
  const [searchParams, setSearchParams] = useSearchParams()
  const [rows, setRows] = useState<Download[]>([])
  const [error, setError] = useState<string | null>(null)
  const [loaded, setLoaded] = useState(false)
  const [filterText, setFilterText] = useState('')
  const [filter, setFilter] = useState<Filter>('all')
  const [busy, setBusy] = useState(false)
  const timer = useRef<number | undefined>(undefined)
  const seen = useRef<Map<number, string>>(new Map())

  const selectedId = Number(searchParams.get('id')) || 0
  const selected = rows.find((d) => d.id === selectedId) ?? null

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

  const visible = useMemo(() => {
    const text = filterText.trim().toLowerCase()
    return rows.filter(
      (d) =>
        (filter === 'all' || bucketOf(d) === filter) &&
        (!text || `${d.title} ${d.query ?? ''} ${d.indexer ?? ''}`.toLowerCase().includes(text)),
    )
  }, [rows, filter, filterText])

  function select(id: number | null) {
    setSearchParams(id ? { id: String(id) } : {}, { replace: true })
  }

  async function act(fn: () => Promise<unknown>, okMsg: string) {
    setBusy(true)
    try {
      await fn()
      toast(okMsg, 'success')
      await refresh()
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Action failed', 'error')
    } finally {
      setBusy(false)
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
    if (!ok) return
    await act(() => removeDownload(d.id, checked), 'Removed')
    if (selectedId === d.id) select(null)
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
    if (ok) {
      await bulk('Cleared', targets, (d) => removeDownload(d.id, false))
      if (targets.some((d) => d.id === selectedId)) select(null)
    }
  }

  const gone = rows.filter((d) => d.gone)

  async function clearGone() {
    if (gone.length === 0) return
    const ok = await confirm({
      title: 'Clear entries no longer in Transmission?',
      message: `${gone.length} entr${gone.length === 1 ? 'y' : 'ies'} will be removed from this list. Nothing is deleted from disk.`,
      confirmLabel: 'Clear',
      danger: true,
    })
    if (!ok) return
    await bulk('Cleared', gone, (d) => removeDownload(d.id, false))
    if (gone.some((d) => d.id === selectedId)) select(null)
  }

  const pausable = rows.filter((d) => d.live && bucketOf(d) === 'active' && d.status !== 'paused' && d.status !== 'preparing')
  const resumable = rows.filter((d) => d.live && d.status === 'paused')

  const tabs: { id: Filter; label: string }[] = [
    { id: 'all', label: 'All' },
    { id: 'active', label: 'Active' },
    { id: 'done', label: 'Done' },
    { id: 'problem', label: 'Errors' },
  ]

  return (
    <div className="page">
      <div className="page-head">
        <h1>Downloads</h1>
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
          {gone.length > 0 && (
            <button type="button" className="btn-link danger" onClick={() => void clearGone()}>
              Clear removed from Transmission ({gone.length})
            </button>
          )}
          {counts.done > 0 && (
            <button type="button" className="btn-link danger" onClick={() => void clearFinished()}>
              Clear finished ({counts.done})
            </button>
          )}
        </div>
      </div>

      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}

      {loaded && rows.length === 0 && !error && (
        <div className="empty-state">
          <strong>No downloads yet</strong>
          <p className="muted">
            Queue one from <Link to="/">Search</Link>. Progress appears here live.
          </p>
        </div>
      )}

      {rows.length > 0 && (
        <div className="split">
          <aside className="split-list">
            <div className="tabs tabs-compact" role="tablist" aria-label="Download status">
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
              className="split-filter"
              placeholder="Filter downloads…"
              aria-label="Filter downloads"
              value={filterText}
              onChange={(e) => setFilterText(e.target.value)}
            />
            <ul className="list">
              {visible.map((d) => (
                <li key={d.id} className={`history-item${d.id === selectedId ? ' is-selected' : ''}`}>
                  <button
                    type="button"
                    className="history-item-main"
                    onClick={() => select(d.id)}
                    aria-current={d.id === selectedId}
                  >
                    <strong title={d.title}>{d.title}</strong>
                    <ProgressBar d={d} />
                    <span className="muted">
                      {d.percentDone.toFixed(0)}% · {statusLabel(d)}
                    </span>
                  </button>
                </li>
              ))}
            </ul>
            {visible.length === 0 && <p className="muted">No downloads match.</p>}
          </aside>

          <section className="split-detail">
            {!selected && <p className="muted">Select a download to see details and files.</p>}
            {selected && (
              <>
                <div className="cached-results-header">
                  <h2>{selected.title}</h2>
                </div>
                <ProgressBar d={selected} />
                <p className="muted download-stats">
                  {selected.percentDone.toFixed(1)}%
                  {selected.sizeWhenDone ? ` of ${formatBytes(selected.sizeWhenDone)}` : ''} · {statusLabel(selected)}
                </p>
                {selected.error && <p className="error">{selected.error}</p>}
                {selected.status === 'missing' && (
                  <p className="error">Missing from Transmission (removed there?). Last update {formatWhen(selected.updatedAt)}.</p>
                )}

                <div className="row-actions detail-actions">
                  {selected.live && selected.status === 'error' && (
                    <button type="button" disabled={busy} onClick={() => void act(() => resumeDownload(selected.id), 'Retrying')}>
                      Retry
                    </button>
                  )}
                  {selected.live && bucketOf(selected) !== 'done' && selected.status !== 'error' && selected.status !== 'preparing' &&
                    (selected.status === 'paused' ? (
                      <button type="button" disabled={busy} onClick={() => void act(() => resumeDownload(selected.id), 'Resumed')}>
                        Resume
                      </button>
                    ) : (
                      <button type="button" className="btn-secondary" disabled={busy} onClick={() => void act(() => pauseDownload(selected.id), 'Paused')}>
                        Pause
                      </button>
                    ))}
                  <button type="button" className="btn-secondary" disabled={busy} onClick={() => void onRemove(selected)}>
                    {selected.status === 'missing' ? 'Clear' : 'Remove'}
                  </button>
                </div>

                <dl className="detail-grid">
                  <dt>Indexer</dt>
                  <dd>{selected.indexer || '—'}</dd>
                  {selected.query && (
                    <>
                      <dt>From search</dt>
                      <dd>
                        <SearchQueryLink query={selected.query} />
                      </dd>
                    </>
                  )}
                  <dt>Peers</dt>
                  <dd>{selected.peersConnected ?? 0}</dd>
                  <dt>Added</dt>
                  <dd>{formatWhen(selected.createdAt)}</dd>
                  <dt>Updated</dt>
                  <dd>{formatWhen(selected.updatedAt)}</dd>
                </dl>

                <h3 className="group-title">Files</h3>
                <FilesPanel id={selected.id} live={!!selected.live} />
              </>
            )}
          </section>
        </div>
      )}
    </div>
  )
}
