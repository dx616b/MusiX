import { FormEvent, useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import ResultList from '../components/ResultList'
import {
  getStoredSearch,
  isAbortError,
  listSearches,
  search,
  type SearchHistory,
  type SearchResult,
} from '../api'

export default function SearchPage() {
  const [searchParams, setSearchParams] = useSearchParams()
  const [query, setQuery] = useState(() => searchParams.get('q') ?? '')
  const [activeQuery, setActiveQuery] = useState('')
  const [musicOnly, setMusicOnly] = useState(() => searchParams.get('musicOnly') !== '0')
  const [relevantOnly, setRelevantOnly] = useState(() => searchParams.get('relevant') !== '0')
  const [loading, setLoading] = useState(false)
  const [searched, setSearched] = useState(false)
  const [fromCache, setFromCache] = useState(false)
  const [missing, setMissing] = useState<string[]>([])
  const [error, setError] = useState<string | null>(null)
  const [results, setResults] = useState<SearchResult[]>([])
  const [history, setHistory] = useState<SearchHistory[]>([])
  const lastRan = useRef('')
  const abortRef = useRef<AbortController | null>(null)

  const loadHistory = useCallback(async () => {
    try {
      const data = await listSearches(12)
      setHistory(data.searches ?? [])
    } catch {
      /* optional */
    }
  }, [])

  const executeSearch = useCallback(
    async (q: string, musicMode: boolean, relevant: boolean) => {
      const trimmed = q.trim()
      if (!trimmed) return
      abortRef.current?.abort()
      const ctrl = new AbortController()
      abortRef.current = ctrl
      setLoading(true)
      setFromCache(false)
      setError(null)
      setMissing([])
      setActiveQuery(trimmed)
      try {
        const data = await search(trimmed, musicMode, ctrl.signal, relevant)
        setResults(data.results ?? [])
        setMissing([...(data.pendingIndexers ?? []), ...(data.failedIndexers ?? [])])
        setSearched(true)
        void loadHistory()
      } catch (err) {
        if (isAbortError(err)) return
        setResults([])
        setSearched(true)
        setError(err instanceof Error ? err.message : 'Search failed')
      } finally {
        if (abortRef.current === ctrl) setLoading(false)
      }
    },
    [loadHistory],
  )

  const loadCached = useCallback(
    async (q: string, musicMode: boolean, relevant: boolean) => {
      abortRef.current?.abort()
      const ctrl = new AbortController()
      abortRef.current = ctrl
      setLoading(true)
      setError(null)
      try {
        const row = await getStoredSearch(q, ctrl.signal)
        setResults(row.results ?? [])
        setActiveQuery(q)
        setFromCache(true)
        setMissing([])
        setSearched(true)
        setLoading(false)
      } catch (err) {
        if (isAbortError(err)) return
        void executeSearch(q, musicMode, relevant)
      }
    },
    [executeSearch],
  )

  useEffect(() => {
    void loadHistory()
  }, [loadHistory])

  useEffect(() => () => abortRef.current?.abort(), [])

  useEffect(() => {
    const q = searchParams.get('q')?.trim() ?? ''
    const nextMusicOnly = searchParams.get('musicOnly') !== '0'
    const nextRelevant = searchParams.get('relevant') !== '0'
    setQuery(q)
    setMusicOnly(nextMusicOnly)
    setRelevantOnly(nextRelevant)
    if (!q || q === lastRan.current) return
    lastRan.current = q
    if (searchParams.get('cached') === '1') void loadCached(q, nextMusicOnly, nextRelevant)
    else void executeSearch(q, nextMusicOnly, nextRelevant)
  }, [searchParams, executeSearch, loadCached])

  function onSubmit(e: FormEvent) {
    e.preventDefault()
    const trimmed = query.trim()
    if (!trimmed) return
    lastRan.current = trimmed
    setSearchParams({ q: trimmed, musicOnly: musicOnly ? '1' : '0', relevant: relevantOnly ? '1' : '0' })
    void executeSearch(trimmed, musicOnly, relevantOnly)
  }

  return (
    <div className="page">
      <h1>Search</h1>
      <form className="search-form" onSubmit={onSubmit}>
        <input
          type="search"
          placeholder="Artist, album, discography…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          aria-label="Search query"
          autoFocus
        />
        <label className="search-toggle" title="Only show music releases">
          <input type="checkbox" checked={musicOnly} onChange={(e) => setMusicOnly(e.target.checked)} />
          Music only
        </label>
        <label className="search-toggle" title="Hide results whose title doesn't contain your search words">
          <input type="checkbox" checked={relevantOnly} onChange={(e) => setRelevantOnly(e.target.checked)} />
          Relevant only
        </label>
        <button type="submit" disabled={loading || !query.trim()}>
          {loading ? 'Searching…' : 'Search'}
        </button>
      </form>

      {history.length > 0 && (
        <div className="recent-searches">
          <span className="muted">Recent:</span>
          {history.map((s) => (
            <button
              key={`${s.query}-${s.searchedAt}`}
              type="button"
              className="chip"
              disabled={loading}
              onClick={() => {
                lastRan.current = s.query
                setQuery(s.query)
                setSearchParams({ q: s.query, cached: '1', musicOnly: musicOnly ? '1' : '0', relevant: relevantOnly ? '1' : '0' })
                void loadCached(s.query, musicOnly, relevantOnly)
              }}
            >
              {s.query}
            </button>
          ))}
        </div>
      )}

      {loading && (
        <div className="skeleton-list" aria-hidden="true">
          {[0, 1, 2, 3].map((i) => (
            <div key={i} className="skeleton-row" />
          ))}
        </div>
      )}
      {loading && (
        <p className="muted" role="status">
          Searching indexers… slow ones are skipped after a few seconds.
        </p>
      )}

      {fromCache && !loading && results.length > 0 && (
        <p className="muted cache-hint">
          Showing saved results.{' '}
          <button type="button" className="text-btn" onClick={() => void executeSearch(activeQuery, musicOnly, relevantOnly)}>
            Search again
          </button>
        </p>
      )}
      {!loading && missing.length > 0 && (
        <p className="warn-banner" role="status">
          {missing.length} indexer{missing.length === 1 ? '' : 's'} didn’t respond in time
          <span className="muted"> ({missing.slice(0, 4).join(', ')}{missing.length > 4 ? ', …' : ''})</span>.{' '}
          <button type="button" className="text-btn" onClick={() => void executeSearch(activeQuery, musicOnly, relevantOnly)}>
            Search again
          </button>
        </p>
      )}
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}

      {!loading && <ResultList results={results} query={activeQuery} />}

      {!loading && !error && searched && results.length === 0 && (
        <div className="empty-state">
          <strong>No results for “{activeQuery}”.</strong>
          <p className="muted">
            Try fewer words{musicOnly ? ', or turn off “Music only” to include every category' : ''}.
          </p>
        </div>
      )}
      {!searched && !loading && history.length === 0 && (
        <div className="empty-state">
          <strong>Find music torrents</strong>
          <p className="muted">Search Prowlarr and Jackett at once. Preview files and stream before you download.</p>
        </div>
      )}
    </div>
  )
}
