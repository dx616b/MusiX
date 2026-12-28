import { memo, useCallback, useDeferredValue, useEffect, useMemo, useState } from 'react'
import TorrentPreviewPanel from './TorrentPreviewPanel'
import { ApiError, formatBytes, magnetForResult, queueDownload, type SearchResult } from '../api'
import { parseQuality, type Quality } from '../quality'
import { useUi } from '../ui/UiProvider'

const PAGE_SIZE = 100

// Lowercase, strip accents and punctuation so "Beyoncé - Lemonade" matches "beyonce lemonade".
function fold(s: string) {
  return s
    .normalize('NFD')
    .replace(/\p{M}/gu, '')
    .toLowerCase()
    .replace(/[^\p{L}\p{N}]+/gu, ' ')
    .trim()
}


const ResultRow = memo(function ResultRow({
  r,
  quality,
  busy,
  queued,
  onPreview,
  onDownload,
}: {
  r: SearchResult
  quality: Quality
  busy: boolean
  queued: boolean
  onPreview: (r: SearchResult) => void
  onDownload: (r: SearchResult) => void
}) {
  return (
    <li className="row result-row">
      <div className="result-meta">
        <strong>{r.title}</strong>
        <span className="muted result-line">
          {quality.format && <span className="badge badge-format">{quality.format}</span>}
          {quality.detail && <span className="badge">{quality.detail}</span>}
          {quality.year && <span className="badge">{quality.year}</span>}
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

type Sort = 'relevance' | 'seeders' | 'size' | 'title'

export default function ResultList({ results, query }: { results: SearchResult[]; query: string }) {
  const { toast } = useUi()
  const [titleFilter, setTitleFilter] = useState('')
  const [indexerFilter, setIndexerFilter] = useState('all')
  const [minSeeders, setMinSeeders] = useState('')
  const [maxSizeGb, setMaxSizeGb] = useState('')
  const [formatFilter, setFormatFilter] = useState('all')
  const [sort, setSort] = useState<Sort>('relevance')
  const [visibleCount, setVisibleCount] = useState(PAGE_SIZE)
  const [busyKey, setBusyKey] = useState<string | null>(null)
  const [queued, setQueued] = useState<Set<string>>(() => new Set())
  const [preview, setPreview] = useState<SearchResult | null>(null)

  const dTitle = useDeferredValue(titleFilter)
  const dIndexer = useDeferredValue(indexerFilter)
  const dMin = useDeferredValue(minSeeders)
  const dMax = useDeferredValue(maxSizeGb)
  const dFormat = useDeferredValue(formatFilter)

  // Position in the original list: unique even when two results share title, indexer and hash.
  const ids = useMemo(() => {
    const m = new Map<SearchResult, number>()
    results.forEach((r, i) => m.set(r, i))
    return m
  }, [results])

  const qualities = useMemo(() => {
    const m = new Map<SearchResult, Quality>()
    for (const r of results) m.set(r, parseQuality(r.title))
    return m
  }, [results])

  const formats = useMemo(() => {
    const set = new Set<string>()
    qualities.forEach((q) => q.format && set.add(q.format))
    return Array.from(set).sort()
  }, [qualities])

  const indexers = useMemo(
    () => Array.from(new Set(results.map((r) => r.indexer).filter(Boolean))).sort((a, b) => a.localeCompare(b)),
    [results],
  )

  // A remembered indexer/format that the current results don't have would hide everything while the
  // dropdown still reads "All"; treat it as "all" until it is available again.
  const effIndexer = dIndexer !== 'all' && indexers.includes(dIndexer) ? dIndexer : 'all'
  const effFormat = dFormat !== 'all' && formats.includes(dFormat) ? dFormat : 'all'

  const filtered = useMemo(() => {
    const words = fold(dTitle).split(' ').filter(Boolean)
    const min = Number(dMin)
    const maxBytes = Number(dMax) * 1024 * 1024 * 1024
    const out = results.filter((r) => {
      if (effIndexer !== 'all' && r.indexer !== effIndexer) return false
      if (effFormat !== 'all' && qualities.get(r)?.format !== effFormat) return false
      if (words.length > 0) {
        const hay = fold(`${r.title} ${r.indexer}`)
        if (!words.every((w) => hay.includes(w))) return false
      }
      if (dMin.trim() !== '' && !Number.isNaN(min) && r.seeders < min) return false
      if (dMax.trim() !== '' && !Number.isNaN(maxBytes) && r.size > maxBytes) return false
      return true
    })
    if (sort === 'size') out.sort((a, b) => b.size - a.size)
    else if (sort === 'title') out.sort((a, b) => a.title.localeCompare(b.title))
    else if (sort === 'seeders') out.sort((a, b) => b.seeders - a.seeders)
    return out
  }, [results, qualities, dTitle, effIndexer, effFormat, dMin, dMax, sort])

  useEffect(() => {
    setVisibleCount(PAGE_SIZE)
  }, [results, dTitle, dIndexer, dFormat, dMin, dMax, sort])

  const onPreview = useCallback((r: SearchResult) => setPreview(r), [])

  const onDownload = useCallback(
    async (r: SearchResult) => {
      const magnet = magnetForResult(r)
      if (!magnet) {
        toast('No magnet, info hash, or download URL for this release', 'error')
        return
      }
      const key = String(ids.get(r))
      setBusyKey(key)
      try {
        await queueDownload({ query, title: r.title, magnet, infoHash: r.infoHash, indexer: r.indexer })
        setQueued((s) => new Set(s).add(key))
        toast(`Queued: ${r.title}`, 'success')
      } catch (err) {
        if (err instanceof ApiError && err.code === 'already_queued') {
          setQueued((s) => new Set(s).add(key))
          toast('Already in downloads', 'info')
          return
        }
        toast(err instanceof Error ? err.message : 'Download failed', 'error')
      } finally {
        setBusyKey(null)
      }
    },
    [query, toast, ids],
  )

  function clearFilters() {
    setTitleFilter('')
    setIndexerFilter('all')
    setFormatFilter('all')
    setMinSeeders('')
    setMaxSizeGb('')
  }

  if (results.length === 0) return null

  const filtersActive = titleFilter || effIndexer !== 'all' || effFormat !== 'all' || minSeeders || maxSizeGb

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
            <select value={indexers.includes(indexerFilter) ? indexerFilter : 'all'} onChange={(e) => setIndexerFilter(e.target.value)}>
              <option value="all">All indexers</option>
              {indexers.map((i) => (
                <option key={i} value={i}>
                  {i}
                </option>
              ))}
            </select>
          </label>
          {formats.length > 0 && (
            <label>
              <span className="muted">Format</span>
              <select value={formats.includes(formatFilter) ? formatFilter : 'all'} onChange={(e) => setFormatFilter(e.target.value)}>
                <option value="all">All formats</option>
                {formats.map((f) => (
                  <option key={f} value={f}>
                    {f}
                  </option>
                ))}
              </select>
            </label>
          )}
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
              <option value="relevance">Best match</option>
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
          const key = String(ids.get(r))
          return (
            <ResultRow
              key={key}
              r={r}
              quality={qualities.get(r) ?? {}}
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
