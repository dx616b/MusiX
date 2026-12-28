import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import ResultList from '../components/ResultList'
import {
  clearAllStoredSearches,
  deleteStoredSearch,
  formatWhen,
  getStoredSearch,
  isAbortError,
  listSearches,
  normalizeSearchQuery,
  type SearchHistory,
} from '../api'
import { useUi } from '../ui/UiProvider'

export default function SearchesPage() {
  const { toast, confirm } = useUi()
  const [searchParams, setSearchParams] = useSearchParams()
  const navigate = useNavigate()
  const [rows, setRows] = useState<SearchHistory[]>([])
  const [loadedList, setLoadedList] = useState(false)
  const [selected, setSelected] = useState<SearchHistory | null>(null)
  const [loadingDetail, setLoadingDetail] = useState(false)
  const [filter, setFilter] = useState('')

  const qFromUrl = searchParams.get('q')?.trim() ?? ''

  const refresh = useCallback(async () => {
    try {
      const data = await listSearches(100)
      setRows(data.searches ?? [])
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Failed to load history', 'error')
    } finally {
      setLoadedList(true)
    }
  }, [toast])

  useEffect(() => {
    void refresh()
  }, [refresh])

  useEffect(() => {
    if (!qFromUrl || !loadedList) {
      if (!qFromUrl) setSelected(null)
      return
    }
    const ctrl = new AbortController()
    setLoadingDetail(true)
    const match = rows.find((r) => normalizeSearchQuery(r.query) === normalizeSearchQuery(qFromUrl))
    getStoredSearch(match?.query ?? qFromUrl, ctrl.signal)
      .then((row) => setSelected(row))
      .catch((err) => {
        if (isAbortError(err)) return
        navigate(`/?q=${encodeURIComponent(qFromUrl)}`, { replace: true })
      })
      .finally(() => {
        if (!ctrl.signal.aborted) setLoadingDetail(false)
      })
    return () => ctrl.abort()
    // rows intentionally excluded: only re-open when the URL query changes
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [qFromUrl, loadedList])

  const visible = useMemo(() => {
    const t = filter.trim().toLowerCase()
    return t ? rows.filter((r) => r.query.toLowerCase().includes(t)) : rows
  }, [rows, filter])

  async function removeOne(query: string) {
    const ok = await confirm({
      title: 'Remove saved search?',
      message: `“${query}” and its saved results will be deleted.`,
      confirmLabel: 'Remove',
      danger: true,
    })
    if (!ok) return
    try {
      await deleteStoredSearch(query)
      if (selected && normalizeSearchQuery(selected.query) === normalizeSearchQuery(query)) {
        setSelected(null)
        setSearchParams({})
      }
      toast('Search removed', 'success')
      await refresh()
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Failed to remove search', 'error')
    }
  }

  async function clearAll() {
    const ok = await confirm({
      title: 'Clear all history?',
      message: 'All saved searches and cached results will be deleted.',
      confirmLabel: 'Clear all',
      danger: true,
    })
    if (!ok) return
    try {
      await clearAllStoredSearches()
      setSelected(null)
      setSearchParams({})
      toast('History cleared', 'success')
      await refresh()
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Failed to clear history', 'error')
    }
  }

  const isSelected = (q: string) => !!selected && normalizeSearchQuery(selected.query) === normalizeSearchQuery(q)

  return (
    <div className="page">
      <div className="page-head">
        <h1>History</h1>
        {rows.length > 0 && (
          <button type="button" className="btn-link danger" onClick={() => void clearAll()}>
            Clear all
          </button>
        )}
      </div>

      {loadedList && rows.length === 0 && (
        <div className="empty-state">
          <strong>No searches yet</strong>
          <p className="muted">
            Your searches show up here with their results, so you can come back without searching again.{' '}
            <Link to="/">Start a search</Link>
          </p>
        </div>
      )}

      {rows.length > 0 && (
        <div className="split">
          <aside className="split-list">
            <input
              type="search"
              className="split-filter"
              placeholder="Filter history…"
              aria-label="Filter history"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
            />
            <ul className="list">
              {visible.map((s) => (
                <li key={s.query} className={`history-item${isSelected(s.query) ? ' is-selected' : ''}`}>
                  <button
                    type="button"
                    className="history-item-main"
                    onClick={() => setSearchParams({ q: s.query })}
                    aria-current={isSelected(s.query)}
                  >
                    <strong>{s.query}</strong>
                    <span className="muted">
                      {s.resultCount} results · {formatWhen(s.searchedAt)}
                    </span>
                  </button>
                  <button
                    type="button"
                    className="icon-btn"
                    aria-label={`Remove ${s.query}`}
                    title="Remove"
                    onClick={() => void removeOne(s.query)}
                  >
                    ✕
                  </button>
                </li>
              ))}
            </ul>
            {visible.length === 0 && <p className="muted">No matching searches.</p>}
          </aside>

          <section className="split-detail">
            {loadingDetail && <p className="muted">Loading saved results…</p>}
            {!selected && !loadingDetail && <p className="muted">Select a search to see its saved results.</p>}
            {selected && !loadingDetail && (
              <>
                <div className="cached-results-header">
                  <h2>{selected.query}</h2>
                  <span className="muted">
                    {selected.resultCount} saved · {formatWhen(selected.searchedAt)}
                  </span>
                  <Link className="btn-link" to={`/?q=${encodeURIComponent(selected.query)}`}>
                    Search again
                  </Link>
                </div>
                {(selected.results?.length ?? 0) === 0 ? (
                  <p className="muted">No results were stored for this query. Use “Search again”.</p>
                ) : (
                  <ResultList results={selected.results ?? []} query={selected.query} />
                )}
              </>
            )}
          </section>
        </div>
      )}
    </div>
  )
}
