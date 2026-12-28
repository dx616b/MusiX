import { memo, useCallback, useDeferredValue, useEffect, useMemo, useState } from 'react'
import TorrentPreviewPanel from './TorrentPreviewPanel'
import { formatBytes, magnetForResult, queueDownload, type SearchResult } from '../api'
import { useUi } from '../ui/UiProvider'

const PAGE_SIZE = 100

function resultKey(r: SearchResult) {
  return `${r.infoHash || r.title}-${r.indexer}`
}

const ResultRow = memo(function ResultRow({
  r,
  busy,
  queued,
  onPreview,
  onDownload,
}: {
  r: SearchResult
  busy: boolean
  queued: boolean
  onPreview: (r: SearchResult) => void
  onDownload: (r: SearchResult) => void
}) {
  return (
    <li className="row result-row">
      <div className="result-meta">
        <strong>{r.title}</strong>
        <span className="muted">
          {r.indexer} · {formatBytes(r.size)} · {r.seeders} seeders
        </span>
      </div>
      <div className="row-actions">
        <button type="button" className="btn-secondary" onClick={() => onPreview(r)}>
          Preview
        </button>
        <button type="button" className={queued ? 'btn-secondary' : undefined} disabled={busy || queued} onClick={() => onDownload(r)}>
          {busy ? 'Adding…' : queued ? 'Queued ✓' : 'Download'}
        </button>
      </div>
    </li>
  )
})

type Sort = 'seeders' | 'size' | 'title'

export default function ResultList({ results, query }: { results: SearchResult[]; query: string }) {
  const { toast } = useUi()
  const [titleFilter, setTitleFilter] = useState('')
  const [indexerFilter, setIndexerFilter] = useState('all')
  const [minSeeders, setMinSeeders] = useState('')
  const [maxSizeGb, setMaxSizeGb] = useState('')
  const [sort, setSort] = useState<Sort>('seeders')
  const [visibleCount, setVisibleCount] = useState(PAGE_SIZE)
  const [busyKey, setBusyKey] = useState<string | null>(null)
  const [queued, setQueued] = useState<Set<string>>(() => new Set())
  const [preview, setPreview] = useState<SearchResult | null>(null)

  const dTitle = useDeferredValue(titleFilter)
  const dIndexer = useDeferredValue(indexerFilter)
  const dMin = useDeferredValue(minSeeders)
  const dMax = useDeferredValue(maxSizeGb)

  const indexers = useMemo(
    () => Array.from(new Set(results.map((r) => r.indexer).filter(Boolean))).sort((a, b) => a.localeCompare(b)),
    [results],
  )

  const filtered = useMemo(() => {
    const text = dTitle.trim().toLowerCase()
    const min = Number(dMin)
    const maxBytes = Number(dMax) * 1024 * 1024 * 1024
    const out = results.filter((r) => {
      if (dIndexer !== 'all' && r.indexer !== dIndexer) return false
      if (text && !`${r.title} ${r.indexer}`.toLowerCase().includes(text)) return false
      if (dMin.trim() !== '' && !Number.isNaN(min) && r.seeders < min) return false
      if (dMax.trim() !== '' && !Number.isNaN(maxBytes) && r.size > maxBytes) return false
      return true
    })
    if (sort === 'size') out.sort((a, b) => b.size - a.size)
    else if (sort === 'title') out.sort((a, b) => a.title.localeCompare(b.title))
    else out.sort((a, b) => b.seeders - a.seeders)
    return out
  }, [results, dTitle, dIndexer, dMin, dMax, sort])

  useEffect(() => {
    setVisibleCount(PAGE_SIZE)
  }, [results, dTitle, dIndexer, dMin, dMax, sort])

  const onPreview = useCallback((r: SearchResult) => setPreview(r), [])

  const onDownload = useCallback(
    async (r: SearchResult) => {
      const magnet = magnetForResult(r)
      if (!magnet) {
        toast('No magnet, info hash, or download URL for this release', 'error')
        return
      }
      const key = resultKey(r)
      setBusyKey(key)
      try {
        await queueDownload({ query, title: r.title, magnet, infoHash: r.infoHash, indexer: r.indexer })
        setQueued((s) => new Set(s).add(key))
        toast(`Queued: ${r.title}`, 'success')
      } catch (err) {
        toast(err instanceof Error ? err.message : 'Download failed', 'error')
      } finally {
        setBusyKey(null)
      }
    },
    [query, toast],
  )

  function clearFilters() {
    setTitleFilter('')
    setIndexerFilter('all')
    setMinSeeders('')
    setMaxSizeGb('')
  }

  if (results.length === 0) return null

  const filtersActive = titleFilter || indexerFilter !== 'all' || minSeeders || maxSizeGb

  return (
    <>
      <div className="card filters-panel">
        <div className="filters-grid">
          <label>
            <span className="muted">Filter</span>
            <input
              type="search"
              value={titleFilter}
              onChange={(e) => setTitleFilter(e.target.value)}
              placeholder="Title or indexer…"
            />
          </label>
          <label>
            <span className="muted">Indexer</span>
            <select value={indexerFilter} onChange={(e) => setIndexerFilter(e.target.value)}>
              <option value="all">All indexers</option>
              {indexers.map((i) => (
                <option key={i} value={i}>
                  {i}
                </option>
              ))}
            </select>
          </label>
          <label>
            <span className="muted">Min seeders</span>
            <input type="number" min={0} value={minSeeders} onChange={(e) => setMinSeeders(e.target.value)} placeholder="0" />
          </label>
          <label>
            <span className="muted">Max size (GB)</span>
            <input type="number" min={0} step={0.1} value={maxSizeGb} onChange={(e) => setMaxSizeGb(e.target.value)} placeholder="Any" />
          </label>
          <label>
            <span className="muted">Sort by</span>
            <select value={sort} onChange={(e) => setSort(e.target.value as Sort)}>
              <option value="seeders">Seeders</option>
              <option value="size">Size</option>
              <option value="title">Title</option>
            </select>
          </label>
        </div>
        <p className="muted filters-summary">
          {filtered.length} of {results.length} results
          {filtersActive && (
            <>
              {' · '}
              <button type="button" className="text-btn" onClick={clearFilters}>
                Clear filters
              </button>
            </>
          )}
        </p>
      </div>

      <ul className="list">
        {filtered.slice(0, visibleCount).map((r) => {
          const key = resultKey(r)
          return (
            <ResultRow
              key={key}
              r={r}
              busy={busyKey === key}
              queued={queued.has(key)}
              onPreview={onPreview}
              onDownload={onDownload}
            />
          )
        })}
      </ul>
      {filtered.length > visibleCount && (
        <p>
          <button type="button" className="btn-secondary" onClick={() => setVisibleCount((n) => n + PAGE_SIZE)}>
            Show more ({filtered.length - visibleCount} remaining)
          </button>
        </p>
      )}
      {filtered.length === 0 && <p className="muted">No results match the current filters.</p>}
      {preview && <TorrentPreviewPanel result={preview} query={query} onClose={() => setPreview(null)} />}
    </>
  )
}
