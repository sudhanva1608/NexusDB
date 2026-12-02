export const clampSplit = (value: number) => Math.min(80, Math.max(20, Math.round(value)))

export default function EditorSplitter({ value, change }: { value: number; change: (value: number) => void }) {
  return <div className="editor-splitter" role="separator" tabIndex={0} aria-label="Editor height" aria-orientation="horizontal"
    aria-controls="query-editor" aria-valuemin={20} aria-valuemax={80} aria-valuenow={value} aria-valuetext={`${value} percent`}
    onKeyDown={event => {
      const next = { ArrowUp: value - 5, ArrowDown: value + 5, Home: 20, End: 80 }[event.key]
      if (next !== undefined) { event.preventDefault(); change(clampSplit(next)) }
    }}
    onPointerDown={event => {
      if (event.button !== 0) return
      event.currentTarget.focus()
      event.currentTarget.setPointerCapture(event.pointerId)
      event.preventDefault()
    }}
    onPointerMove={event => {
      const divider = event.currentTarget
      if (!divider.hasPointerCapture(event.pointerId) || !divider.parentElement) return
      const panels = divider.parentElement.getBoundingClientRect()
      change(clampSplit(100 * (event.clientY - panels.top - divider.offsetHeight / 2) / (panels.height - divider.offsetHeight)))
    }}
    onPointerUp={event => { if (event.currentTarget.hasPointerCapture(event.pointerId)) event.currentTarget.releasePointerCapture(event.pointerId) }}
  />
}
