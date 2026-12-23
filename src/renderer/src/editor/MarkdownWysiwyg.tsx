import { useEffect, useRef } from 'react'
import { EditorContent, useEditor } from '@tiptap/react'
import StarterKit from '@tiptap/starter-kit'
import Link from '@tiptap/extension-link'
import TaskList from '@tiptap/extension-task-list'
import TaskItem from '@tiptap/extension-task-item'
import Image from '@tiptap/extension-image'
import Table from '@tiptap/extension-table'
import TableRow from '@tiptap/extension-table-row'
import TableHeader from '@tiptap/extension-table-header'
import TableCell from '@tiptap/extension-table-cell'
import { Markdown } from 'tiptap-markdown'
import type { monaco } from '@/lib/monaco'
import { FindBar } from '@/components/FindBar'

type Storage = { markdown: { getMarkdown(): string } }

/**
 * Editable Markdown preview (IDE-like "Preview" that you can type in). Edits are serialized
 * back to Markdown and written into the same Monaco model (one undoable edit), so the file, dirty
 * state, save and change markers all work as for typing in the source.
 */
export function MarkdownWysiwyg({ model }: { model: monaco.editor.ITextModel }) {
  const applying = useRef(false)
  const wrap = useRef<HTMLDivElement>(null)
  const body = useRef<HTMLDivElement>(null)
  const editor = useEditor({
    extensions: [
      StarterKit,
      Link.configure({ openOnClick: false, autolink: true }),
      TaskList,
      TaskItem.configure({ nested: true }),
      Image,
      Table.configure({ resizable: false }),
      TableRow,
      TableHeader,
      TableCell,
      Markdown.configure({ html: true, tightLists: true, bulletListMarker: '-', linkify: true, breaks: false, transformPastedText: true })
    ],
    content: model.getValue(),
    editorProps: { attributes: { class: 'md-wysiwyg outline-none' } },
    onUpdate: ({ editor: ed }) => {
      // Only the user's own edits go to the file. TipTap normalizes the document when it loads
      // it; that must never rewrite (and dirty) a file nobody touched.
      if (!ed.isFocused) return
      const md = (ed.storage as unknown as Storage).markdown.getMarkdown()
      const cur = model.getValue()
      const next = md + (cur.endsWith('\n') && !md.endsWith('\n') ? '\n' : '')
      if (next === cur) return
      applying.current = true
      model.pushEditOperations([], [{ range: model.getFullModelRange(), text: next }], () => null)
      applying.current = false
    }
  })

  // Source edits (typed in the code editor or reloaded from disk) flow into the preview while
  // the preview itself is not being edited.
  useEffect(() => {
    if (!editor) return
    const sync = () => {
      if (applying.current || editor.isFocused) return
      const md = (editor.storage as unknown as Storage).markdown.getMarkdown()
      if (md.trim() !== model.getValue().trim()) editor.commands.setContent(model.getValue(), false)
    }
    sync()
    let t: ReturnType<typeof setTimeout> | null = null
    const sub = model.onDidChangeContent(() => {
      if (applying.current) return
      if (t) clearTimeout(t)
      t = setTimeout(sync, 150)
    })
    return () => {
      if (t) clearTimeout(t)
      sub.dispose()
    }
  }, [editor, model])

  return (
    // tabIndex: ⌘F also works when the preview was only clicked, not edited.
    <div ref={wrap} tabIndex={-1} className="relative h-full outline-none">
      <FindBar scope={wrap} target={body} />
      <div ref={body} className="selectable h-full overflow-auto px-8 py-6 text-[14px] leading-relaxed" onClick={() => editor?.commands.focus()}>
        <EditorContent editor={editor} />
      </div>
    </div>
  )
}
