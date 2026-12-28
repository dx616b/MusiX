import { useEffect, useMemo, useState } from 'react'
import {
  ApiError,
  formatBytes,
  isAbortError,
  PREVIEW_METADATA_TIMEOUT_SECS,
  previewTorrent,
  queueDownload,
  magnetForResult,
  releaseTorrentSession,
  torrentStreamUrl,
  type SearchResult,
  type TorrentPreview,
} from '../api'
import { usePlayer } from '../player/PlayerContext'
import { useUi } from '../ui/UiProvider'
import { trackTorrentSession, untrackTorrentSession } from '../torrentSessionTracking'

type Props = {
  result: SearchResult
  query?: string
  onClose: () => void
}

function FileRow({
  file,
  streamOpts,
  onPlay,
  active,
  paused,
  selected,
  onToggle,
}: {
  file: TorrentPreview['files'][0]
  streamOpts: {
    magnet?: string
    infoHash?: string
    downloadUrl?: string
    title: string
  }
  onPlay: () => void
  active: boolean
  paused: boolean
  selected: boolean
  onToggle: () => void
}) {
  return (
    <li className="row preview-file-row">
      <input
        type="checkbox"
        className="file-check"
        checked={selected}
        onChange={onToggle}
        aria-label={`Select ${file.path}`}
      />
      <div className="result-meta">
        <span className="file-path">{file.path}</span>
        <span className="muted">{formatBytes(file.size)}</span>
        {active && (
          <span className="muted now-playing-badge">{paused ? 'Paused' : 'Playing'}</span>
        )}
      </div>
      <div className="row-actions">
        {file.audio && (
          <button type="button" className="btn-secondary" onClick={onPlay}>
            {active ? (paused ? 'Resume' : 'Pause') : 'Play'}
          </button>
        )}
        <a
          className="btn-link"
          href={torrentStreamUrl({ ...streamOpts, path: file.path, download: true })}
          download
        >
          Save
        </a>
      </div>
    </li>
  )
}

export default function TorrentPreviewPanel({ result, query, onClose }: Props) {
  const { play, toggle, isActive, playing, track } = usePlayer()
  const { toast } = useUi()
  const [selected, setSelected] = useState<Set<number>>(() => new Set())
  const [queueing, setQueueing] = useState(false)
  const [preview, setPreview] = useState<TorrentPreview | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [timedOut, setTimedOut] = useState(false)

  useEffect(() => {
    const ctrl = new AbortController()
    let cancelled = false
    setLoading(true)
    setError(null)
    setTimedOut(false)
    void previewTorrent({
      magnet: result.magnetUri,
      infoHash: result.infoHash,
      downloadUrl: result.downloadUrl,
      title: result.title,
    }, ctrl.signal)
      .then((data) => {
        if (!cancelled) setPreview(data)
      })
      .catch((err) => {
        if (isAbortError(err)) return
        if (!cancelled) {
          if (err instanceof ApiError && err.isTimeout) {
            const secs = err.timeoutSecs ?? PREVIEW_METADATA_TIMEOUT_SECS
            setTimedOut(true)
            setError(`Timed out after ${secs}s — no metadata from the swarm. Try again or queue the download.`)
            return
          }
          setTimedOut(false)
          setError(err instanceof Error ? err.message : 'Preview failed')
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
      ctrl.abort()
    }
  }, [result])

  useEffect(() => {
    const ih = preview?.infoHash?.trim().toLowerCase()
    if (!ih) return
    trackTorrentSession(ih)
    return () => {
      untrackTorrentSession(ih)
      void releaseTorrentSession(ih)
    }
  }, [preview?.infoHash])

  const streamOpts = {
    infoHash: preview?.infoHash || result.infoHash,
    magnet: result.magnetUri,
    downloadUrl: result.downloadUrl,
    title: result.title,
  }

  const audioFiles = useMemo(() => preview?.files.filter((f) => f.audio) ?? [], [preview])
  const otherFiles = preview?.files.filter((f) => !f.audio) ?? []

  function toggleFile(i: number) {
    setSelected((s) => {
      const next = new Set(s)
      if (next.has(i)) next.delete(i)
      else next.add(i)
      return next
    })
  }

  const selectedSize = useMemo(
    () => (preview?.files ?? []).filter((f) => selected.has(f.index)).reduce((n, f) => n + f.size, 0),
    [preview, selected],
  )

  async function queue(files?: number[]) {
    const magnet = magnetForResult(result)
    if (!magnet) {
      toast('No magnet, info hash, or download URL for this release', 'error')
      return
    }
    setQueueing(true)
    try {
      await queueDownload({
        query,
        title: result.title,
        magnet,
        infoHash: preview?.infoHash || result.infoHash,
        indexer: result.indexer,
        ...(files ? { files, fileCount: preview?.fileCount } : {}),
      })
      toast(files ? `Queued ${files.length} file${files.length === 1 ? '' : 's'}: ${result.title}` : `Queued: ${result.title}`, 'success')
      if (files) setSelected(new Set())
    } catch (err) {
      if (err instanceof ApiError && err.code === 'already_queued') toast('Already in downloads', 'info')
      else toast(err instanceof Error ? err.message : 'Download failed', 'error')
    } finally {
      setQueueing(false)
    }
  }

  function handlePlay(filePath: string, streamSrc: string) {
    if (isActive(streamSrc)) {
      toggle()
      return
    }
    play({
      src: streamSrc,
      torrentTitle: result.title,
      filePath,
    })
  }

  return (
    <div className="preview-overlay" role="dialog" aria-modal="true">
      <div className="preview-panel card">
        <div className="preview-header">
          <div>
            <h2>Torrent preview</h2>
            <p className="muted">{result.title}</p>
            {query && <p className="muted">Search: {query}</p>}
            {track && (
              <p className="muted play-hint">Playback continues in the bar below when you close this or switch tabs.</p>
            )}
          </div>
          <button type="button" className="btn-link" onClick={onClose}>
            Close
          </button>
        </div>

        {loading && (
          <p className="muted">Fetching files… (up to {PREVIEW_METADATA_TIMEOUT_SECS}s)</p>
        )}
        {error && (
          <p className={timedOut ? 'error preview-timeout' : 'error'}>{error}</p>
        )}

        {preview && (
          <div className="preview-actions">
            <button
              type="button"
              disabled={queueing || selected.size === 0}
              onClick={() => void queue(Array.from(selected).sort((a, b) => a - b))}
            >
              {queueing ? 'Adding…' : selected.size > 0 ? `Download selected (${selected.size} · ${formatBytes(selectedSize)})` : 'Tick files to download only those'}
            </button>
            <button type="button" className="btn-secondary" disabled={queueing} onClick={() => void queue()}>
              Download all ({formatBytes(preview.totalSize)})
            </button>
          </div>
        )}

        {preview && (
          <div className="preview-body">
            <p className="muted preview-summary">
              {preview.name} · {preview.fileCount} file{preview.fileCount === 1 ? '' : 's'} ·{' '}
              {formatBytes(preview.totalSize)}
              {preview.truncated ? ' (list truncated)' : ''}
            </p>
            <p className="muted play-hint">Play streams from the swarm; buffering may take a moment.</p>
            {audioFiles.length > 0 && (
              <>
                <h3>
                  Audio ({audioFiles.length}){' '}
                  <button
                    type="button"
                    className="text-btn"
                    onClick={() => setSelected(new Set(audioFiles.map((f) => f.index)))}
                  >
                    Select all
                  </button>{' '}
                  {selected.size > 0 && (
                    <button type="button" className="text-btn" onClick={() => setSelected(new Set())}>
                      Clear
                    </button>
                  )}
                </h3>
                <ul className="list preview-files">
                  {audioFiles.map((f) => {
                    const streamSrc = torrentStreamUrl({ ...streamOpts, path: f.path })
                    const active = isActive(streamSrc)
                    return (
                      <FileRow
                        key={f.path}
                        file={f}
                        streamOpts={streamOpts}
                        active={active}
                        paused={active && !playing}
                        selected={selected.has(f.index)}
                        onToggle={() => toggleFile(f.index)}
                        onPlay={() => handlePlay(f.path, streamSrc)}
                      />
                    )
                  })}
                </ul>
              </>
            )}
            {otherFiles.length > 0 && (
              <>
                <h3>Other ({otherFiles.length})</h3>
                <ul className="list preview-files">
                  {otherFiles.map((f) => (
                    <li key={f.path} className="row">
                      <span className="file-path">{f.path}</span>
                      <span className="muted">{formatBytes(f.size)}</span>
                    </li>
                  ))}
                </ul>
              </>
            )}
          </div>
        )}
      </div>
    </div>
  )
}
