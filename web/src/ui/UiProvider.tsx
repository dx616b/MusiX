import { createContext, ReactNode, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'

type ToastKind = 'info' | 'success' | 'error'
type Toast = { id: number; kind: ToastKind; text: string }
type ConfirmOpts = { title: string; message?: string; confirmLabel?: string; danger?: boolean; optionLabel?: string }

type UiApi = {
  toast: (text: string, kind?: ToastKind) => void
  confirm: (opts: ConfirmOpts) => Promise<boolean>
  confirmWithOption: (opts: ConfirmOpts) => Promise<{ ok: boolean; checked: boolean }>
}

const UiContext = createContext<UiApi | null>(null)

export function useUi(): UiApi {
  const ctx = useContext(UiContext)
  if (!ctx) throw new Error('useUi must be used inside UiProvider')
  return ctx
}

export function UiProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([])
  const [dialog, setDialog] = useState<(ConfirmOpts & { resolve: (r: { ok: boolean; checked: boolean }) => void }) | null>(null)
  const [optionChecked, setOptionChecked] = useState(false)
  const nextId = useRef(1)

  const toast = useCallback((text: string, kind: ToastKind = 'info') => {
    const id = nextId.current++
    setToasts((t) => [...t.slice(-3), { id, kind, text }])
    window.setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), kind === 'error' ? 7000 : 3500)
  }, [])

  const confirmWithOption = useCallback(
    (opts: ConfirmOpts) =>
      new Promise<{ ok: boolean; checked: boolean }>((resolve) => {
        setOptionChecked(false)
        setDialog({ ...opts, resolve })
      }),
    [],
  )
  const confirm = useCallback(async (opts: ConfirmOpts) => (await confirmWithOption(opts)).ok, [confirmWithOption])

  const close = (ok: boolean) => {
    dialog?.resolve({ ok, checked: ok && optionChecked })
    setDialog(null)
  }

  useEffect(() => {
    if (!dialog) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        dialog.resolve({ ok: false, checked: false })
        setDialog(null)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [dialog])

  const api = useMemo(() => ({ toast, confirm, confirmWithOption }), [toast, confirm, confirmWithOption])

  return (
    <UiContext.Provider value={api}>
      {children}
      <div className="toasts" role="status" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.id} className={`toast toast-${t.kind}`}>
            {t.text}
          </div>
        ))}
      </div>
      {dialog && (
        <div className="preview-overlay" role="alertdialog" aria-modal="true" aria-label={dialog.title}>
          <div className="card confirm-dialog">
            <h2>{dialog.title}</h2>
            {dialog.message && <p className="muted">{dialog.message}</p>}
            {dialog.optionLabel && (
              <label className="check">
                <input type="checkbox" checked={optionChecked} onChange={(e) => setOptionChecked(e.target.checked)} />
                {dialog.optionLabel}
              </label>
            )}
            <div className="confirm-actions">
              <button type="button" className="btn-secondary" onClick={() => close(false)}>
                Cancel
              </button>
              <button type="button" className={dialog.danger ? 'danger-btn' : undefined} autoFocus onClick={() => close(true)}>
                {dialog.confirmLabel ?? 'Confirm'}
              </button>
            </div>
          </div>
        </div>
      )}
    </UiContext.Provider>
  )
}
