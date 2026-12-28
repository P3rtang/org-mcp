import { Plugin } from "@opencode/plugin/tui"
import { spawnSync } from "node:child_process"
import { existsSync, mkdirSync, readFileSync, renameSync, statSync, watch, writeFileSync } from "node:fs"
import { homedir } from "node:os"
import { basename, dirname, isAbsolute, join } from "node:path"
import { fileURLToPath } from "node:url"
import { Show, createEffect, createMemo, createSignal, on } from "solid-js"

// Org MCP pins: pinned Org/Markdown item UIDs rendered in the session
// sidebar, so key tasks stay visible and referenceable across a long
// OpenCode session. /orgpins opens a panel to navigate pins and read
// the selected item's source content.
//
// Pins live in a shared JSON file (~/.config/org-mcp/pins.json,
// override ORG_MCP_PINS_FILE or the pinsFile plugin option) written by
// both this plugin's commands and the org-mcp `pin_item` MCP tool, so
// the agent can pin items too. The plugin watches the file and mirrors
// it into plugin storage, which drives the reactive sidebar slot.
// Resolution goes through the `org-mcp item` CLI, cached by file mtime.

type Pin = {
  path: string
  uid: string
}

type ResolvedItem = {
  uid: string
  type: string
  preview: string
  status?: string
  level: number
  line: number
  parent_uid: string
  path: string
  content?: string
  contentMarkdown?: string
}

const cache = new Map<string, { mtimeMs: number; item: ResolvedItem | null }>()

function truncate(text: string, max: number): string {
  return text.length > max ? text.slice(0, max - 1) + "…" : text
}

function defaultPinsFile(): string {
  const override = process.env.ORG_MCP_PINS_FILE
  if (override) return override
  if (process.platform === "win32") {
    return join(process.env.APPDATA || join(homedir(), "AppData", "Roaming"), "org-mcp", "pins.json")
  }
  const configHome = process.env.XDG_CONFIG_HOME || join(homedir(), ".config")
  return join(configHome, "org-mcp", "pins.json")
}

export default Plugin.define({
  id: "org-mcp.pins.tui",
  async setup(context) {
    // Syntax highlighting via OpenTUI Tree-sitter grammars. Dynamic
    // imports: a missing package must degrade to plain text, never
    // fail plugin load. Markdown uses the bundled grammar; org has
    // none upstream, so register the vendored tree-sitter-org parser
    // (grammars/, @krisfremen/tree-sitter-org WASM, ABI 14 compatible
    // with web-tree-sitter 0.25) on the shared global client.
    let orgParserReady = false
    let orgError = ""
    try {
      const core: any = await import("@opentui/core")
      const client = core.getTreeSitterClient()
      await client.initialize()
      const pluginDir = dirname(fileURLToPath(import.meta.url))
      const candidates = [
        join(pluginDir, "grammars"),
        join(homedir(), ".config", "opencode", "plugins", "org-mcp-pins", "grammars"),
      ]
      const grammarDir =
        candidates.find((d) => existsSync(join(d, "tree-sitter-org.wasm"))) || candidates[0]
      await client.addFiletypeParser({
        filetype: "org",
        wasm: join(grammarDir, "tree-sitter-org.wasm"),
        queries: { highlights: [join(grammarDir, "highlights.scm")] },
      })
      orgParserReady = true
    } catch (e: any) {
      orgError = String(e?.message || e)
    }

    // Palette for capture names our queries emit (org + standard).
    const paletteDefs = (RGBA: any) => ({
      default: { fg: RGBA.fromHex("#E6EDF3") },
      keyword: { fg: RGBA.fromHex("#FF7B72"), bold: true },
      string: { fg: RGBA.fromHex("#A5D6FF") },
      comment: { fg: RGBA.fromHex("#8B949E"), italic: true },
      number: { fg: RGBA.fromHex("#79C0FF") },
      constant: { fg: RGBA.fromHex("#79C0FF") },
      title: { fg: RGBA.fromHex("#79C0FF"), bold: true },
      tag: { fg: RGBA.fromHex("#FFA657") },
      property: { fg: RGBA.fromHex("#79C0FF") },
      type: { fg: RGBA.fromHex("#FFA657") },
      function: { fg: RGBA.fromHex("#D2A8FF") },
      variable: { fg: RGBA.fromHex("#E6EDF3") },
      operator: { fg: RGBA.fromHex("#FF7B72") },
      punctuation: { fg: RGBA.fromHex("#F0F6FC") },
      "punctuation.special": { fg: RGBA.fromHex("#FF7B72") },
      "punctuation.bracket": { fg: RGBA.fromHex("#FF7B72") },
      "punctuation.delimiter": { fg: RGBA.fromHex("#8B949E") },
    })

    let syntaxStyle: any = null
    let styleSource = "none"
    try {
      const themePkg: any = await import("@opentui/theme/tui")
      syntaxStyle = themePkg.generateSyntax(context.theme, context.renderer.nativeScene)
      styleSource = "theme"
    } catch {
      try {
        const core: any = await import("@opentui/core")
        syntaxStyle = core.SyntaxStyle.fromStyles(
          paletteDefs(core.RGBA),
          context.renderer.nativeScene,
        )
        styleSource = "palette"
      } catch {
        syntaxStyle = null
      }
    }
    if (syntaxStyle) {
      // Fill in capture names the theme style may not register (our
      // org queries use title/tag/property/punctuation.* heavily).
      try {
        const core: any = await import("@opentui/core")
        const defs = paletteDefs(core.RGBA)
        for (const [name, def] of Object.entries(defs)) {
          try {
            if (!syntaxStyle.getStyle?.(name)) syntaxStyle.registerStyle(name, def)
          } catch {}
        }
      } catch {}
    }
    if (!orgParserReady) {
      context.ui.toast.show({
        message: `Org pins: org grammar registration failed: ${orgError || "unknown error"}`,
        variant: "error",
      })
    }
    if (!syntaxStyle) {
      context.ui.toast.show({
        message: "Org pins: no syntax style available, showing plain text",
        variant: "error",
      })
    }
    const binary =
      typeof context.options?.binary === "string" && context.options.binary
        ? context.options.binary
        : "org-mcp"
    const pinsFile =
      typeof context.options?.pinsFile === "string" && context.options.pinsFile
        ? context.options.pinsFile
        : defaultPinsFile()
    const workspaceDir = context.location?.directory ?? "."

    const [state, updatePins] = context.storage.store("pins", {
      initial: { pins: [] as Pin[] },
    })

    // Selected pin index, shared between the sidebar (click opens the
    // panel at that pin) and the panel itself (j/k and row clicks).
    const [pinIndex, setPinIndex] = createSignal(0)

    function pinMouseDown(index: number, openPanel: boolean) {
      return (event: any) => {
        event?.preventDefault?.()
        setPinIndex(index)
        if (openPanel) context.ui.panel.open("orgmcp.pins")
      }
    }

    function normalizePin(pin: Pin): Pin {
      return {
        path: isAbsolute(pin.path) ? pin.path : join(workspaceDir, pin.path),
        uid: pin.uid,
      }
    }

    function readPinsFile(): Pin[] {
      try {
        const decoded = JSON.parse(readFileSync(pinsFile, "utf8")) as { pins?: Pin[] }
        if (!Array.isArray(decoded.pins)) return []
        return decoded.pins
          .filter((p) => p && typeof p.path === "string" && typeof p.uid === "string")
          .map(normalizePin)
      } catch {
        return []
      }
    }

    function writePinsFile(pins: Pin[]) {
      mkdirSync(dirname(pinsFile), { recursive: true })
      const tmp = pinsFile + ".tmp"
      writeFileSync(tmp, JSON.stringify({ pins }, null, 2) + "\n")
      renameSync(tmp, pinsFile)
    }

    // Mirror the file into reactive storage so the sidebar re-renders
    // on external changes (e.g. pin_item tool calls by the agent).
    let lastSynced = ""
    let syncChain: Promise<void> = Promise.resolve()
    function syncFromFile(force = false): Promise<void> {
      syncChain = syncChain.then(async () => {
        const pins = readPinsFile()
        const serialized = JSON.stringify(pins)
        if (!force && serialized === lastSynced) return
        lastSynced = serialized
        await updatePins((draft) => {
          draft.pins = pins
        })
      })
      return syncChain
    }

    // Startup: merge any pins previously kept only in plugin storage
    // into the shared file, then mirror the file.
    const storedPins = (state.pins as Pin[]).map(normalizePin)
    if (storedPins.length > 0) {
      const merged = readPinsFile()
      for (const pin of storedPins) {
        if (!merged.some((p) => p.path === pin.path && p.uid === pin.uid)) merged.push(pin)
      }
      try {
        writePinsFile(merged)
      } catch {
        // Storage copy still renders via the sync below if the file
        // could not be written; the watcher picks it up later.
      }
    }
    void syncFromFile(true)

    let watcher: { close: () => void } | null = null
    try {
      mkdirSync(dirname(pinsFile), { recursive: true })
      watcher = watch(dirname(pinsFile), (_event, filename) => {
        if (filename && basename(filename) === basename(pinsFile)) {
          void syncFromFile()
        }
      })
    } catch {
      watcher = null
    }

    function resolvePin(pin: Pin): ResolvedItem | null {
      let mtimeMs: number
      try {
        mtimeMs = statSync(pin.path).mtimeMs
      } catch {
        return null
      }
      const key = `${pin.path}\u0000${pin.uid}`
      const hit = cache.get(key)
      if (hit && hit.mtimeMs === mtimeMs) return hit.item

      let item: ResolvedItem | null = null
      try {
        const out = spawnSync(
          binary,
          ["item", pin.uid, "--path", pin.path, "--content", "--max-lines", "200"],
          {
            encoding: "utf8",
            timeout: 5000,
          },
        )
        if (out.status === 0 && out.stdout) {
          const line = out.stdout.trim().split("\n").pop() ?? ""
          item = JSON.parse(line) as ResolvedItem
        }
        if (item) {
          // Server-rendered Markdown for table segments: the panel's
          // <markdown> renderer parses those reliably, unlike raw
          // dedented org pipe lines fed as a fragment.
          try {
            const mdOut = spawnSync(
              binary,
              ["item", pin.uid, "--path", pin.path, "--content", "--format", "markdown", "--max-lines", "200"],
              { encoding: "utf8", timeout: 5000 },
            )
            if (mdOut.status === 0 && mdOut.stdout) {
              const mdLine = mdOut.stdout.trim().split("\n").pop() ?? ""
              const mdItem = JSON.parse(mdLine) as ResolvedItem
              item = { ...item, contentMarkdown: mdItem.content }
            }
          } catch {}
        }

      } catch {
        item = null
      }
      cache.set(key, { mtimeMs, item })
      return item
    }

    function pinLabel(pin: Pin, maxChars = 48): string {
      const item = resolvePin(pin)
      if (!item) return `${pin.uid} (unresolved)`
      const head = `${item.status ? item.status + " " : ""}${item.preview}`
      const shown = maxChars > 0 ? truncate(head, maxChars) : head
      return `${shown} (${pin.uid}${item.line ? ":" + item.line : ""})`
    }

    function headingLevelOf(line: string): number {
      const match = line.match(/^(\*+|#+)\s/)
      return match ? match[1].length : 0
    }

    function subtreeLines(pin: Pin, item: ResolvedItem): string[] {
      if (item.content) {
        return item.content.replace(/\n$/, "").split("\n")
      }
      // Fallback (e.g. an older org-mcp on PATH without --content):
      // slice the raw file from the item's line to the end of its
      // subtree — next heading of equal-or-higher level for headers,
      // next 30 lines otherwise.
      try {
        const lines = readFileSync(pin.path, "utf8").split("\n")
        const start = Math.max(0, (item.line || 1) - 1)
        let end = Math.min(lines.length, start + 30)
        if (item.type === "header") {
          end = lines.length
          for (let i = start + 1; i < lines.length; i++) {
            const level = headingLevelOf(lines[i])
            if (level > 0 && level <= item.level) {
              end = i
              break
            }
          }
          end = Math.min(end, start + 200)
        }
        return lines.slice(start, end)
      } catch {
        return []
      }
    }

    // Word-wrap one rendered line to the panel width with a hanging
    // indent: continuation rows align under the line's content (its
    // leading indentation, plus bullet-marker width) instead of
    // restarting at column 0, which keeps nested bullets readable.
    function wrapLine(line: string, width: number): string[] {
      if (line.length <= width) return [line]
      const indent = line.match(/^ */)?.[0] ?? ""
      const rest = line.slice(indent.length)
      let extra = ""
      if (rest.startsWith("- [ ] ") || rest.startsWith("- [x] ") || rest.startsWith("- [X] ")) {
        extra = "      "
      } else if (rest.startsWith("- ")) {
        extra = "  "
      }
      const hanging = indent + extra
      let avail = Math.max(10, width - indent.length)
      const contAvail = Math.max(10, width - hanging.length)
      const rows: string[] = []
      let current = ""
      const pushWord = (word: string) => {
        let w = word
        while (w.length > avail) {
          rows.push((rows.length === 0 ? indent : hanging) + w.slice(0, avail))
          w = w.slice(avail)
          avail = contAvail
        }
        current = w
      }
      for (const word of rest.split(" ")) {
        if (current.length === 0) {
          pushWord(word)
        } else if (current.length + 1 + word.length <= avail) {
          current += " " + word
        } else {
          rows.push((rows.length === 0 ? indent : hanging) + current)
          avail = contAvail
          pushWord(word)
        }
      }
      if (current.length > 0 || rows.length === 0) {
        rows.push((rows.length === 0 ? indent : hanging) + current)
      }
      return rows
    }

    // Split a rendered subtree into table blocks (contiguous pipe
    // lines outside fenced code) and everything else. Tables render
    // as real tables via <markdown>; the rest stays in the file's own
    // mode (<code> highlighting or wrapped text).
    // Strip the common leading indentation so org-rendered tables
    // (indented under their header) parse as GFM tables instead of
    // indented code blocks.
    function dedent(text: string): string {
      const lines = text.split("\n")
      const indents = lines
        .filter((l) => l.trim())
        .map((l) => l.match(/^ */)?.[0].length || 0)
      const min = indents.length ? Math.min(...indents) : 0
      return lines
        .map((l) => {
          const line = min === 0 ? l : l.slice(min)
          // Org ruler rows (|---+---|) are invalid Markdown delimiter
          // rows (the '+' intersections fail the GFM delimiter cell
          // grammar); rewrite each ruler cell as " --- ".
          if (/^[\s|+\-]*$/.test(line) && line.includes("-") && line.includes("|")) {
            let parts = line.trim().split("|")
            if (parts[0] === "") parts = parts.slice(1)
            if (parts[parts.length - 1] === "") parts = parts.slice(0, -1)
            if (parts.length > 0) return "|" + parts.map(() => " --- ").join("|") + "|"
          }
          return line
        })
        .join("\n")
    }

    function segmentSubtree(lines: string[]): { kind: "table" | "code"; text: string }[] {
      const segments: { kind: "table" | "code"; text: string }[] = []
      let inFence = false
      for (const line of lines) {
        const fenceLine = line.trimStart().startsWith("```")
        const kind = !inFence && !fenceLine && /^\s*\|/.test(line) ? "table" : "code"
        const last = segments[segments.length - 1]
        if (last && last.kind === kind) {
          last.text += "\n" + line
        } else {
          segments.push({ kind, text: line })
        }
        if (fenceLine) inFence = !inFence
      }
      return segments
    }

    function PinExcerpt(props: { pin: Pin; width?: number }) {
      // Reactive: props.pin is a getter that changes as the selection
      // moves; memos reading it keep the excerpt in sync (a plain body
      // read would freeze on the first pin ever shown).
      const item = createMemo(() => resolvePin(props.pin))
      const codeFiletype = () => (/\.(md|markdown)$/i.test(props.pin.path) ? "markdown" : "org")
      const useCode = () =>
        syntaxStyle !== null &&
        (codeFiletype() === "markdown" || orgParserReady)
      const segments = createMemo(() => {
        const resolved = item()
        if (!resolved) return []
        const orgSegments = segmentSubtree(subtreeLines(props.pin, resolved))
        const mdTables = resolved.contentMarkdown
          ? segmentSubtree(resolved.contentMarkdown.replace(/\n$/, "").split("\n"))
              .filter((s) => s.kind === "table")
              .map((s) => s.text)
          : []
        let tableIndex = 0
        return orgSegments.map((seg) =>
          seg.kind === "table"
            ? { ...seg, text: mdTables[tableIndex++] ?? dedent(seg.text) }
            : seg,
        )
      })
      const wrapWidth = () => Math.max(20, (props.width || 72) - 2)
      const title = () => {
        const resolved = item()
        // Location only: the rendered first line already carries the
        // item's own marker (e.g. "*** TODO …"), so repeating
        // type/status here would show TODO twice.
        return resolved ? `${props.pin.path}:${resolved.line}` : `${props.pin.path} — unresolved`
      }
      return (
        <box flexDirection="column">
          <text fg={context.theme.text.base}>{title()}</text>
          {segments().map((seg) =>
            seg.kind === "table" && syntaxStyle ? (
              <markdown content={dedent(seg.text)} syntaxStyle={syntaxStyle} />
            ) : useCode() ? (
              <code content={seg.text} filetype={codeFiletype()} syntaxStyle={syntaxStyle} />
            ) : (
              seg.text
                .split("\n")
                .flatMap((line) => wrapLine(line, wrapWidth()))
                .map((line) => <text fg={context.theme.text.base}>{line || " "}</text>)
            ),
          )}
        </box>
      )
    }

    function PinsPanel(props: { panel: any }) {
      const pins = () => state.pins as Pin[]

      context.keymap.layer(() => ({
        commands: [
          {
            id: "orgmcp.pins.next",
            bind: "j",
            run: () => setPinIndex((i) => Math.min(i + 1, Math.max(0, pins().length - 1))),
          },
          {
            id: "orgmcp.pins.prev",
            bind: "k",
            run: () => setPinIndex((i) => Math.max(0, i - 1)),
          },
          {
            id: "orgmcp.pins.fullscreen",
            bind: "f",
            run: () => props.panel.toggleFullscreen(),
          },
          {
            id: "orgmcp.pins.close",
            bind: "q",
            run: () => props.panel.close(),
          },
        ],
        bindings: ["orgmcp.pins.next", "orgmcp.pins.prev", "orgmcp.pins.fullscreen", "orgmcp.pins.close"],
      }))

      const selected = () => {
        const list = pins()
        if (list.length === 0) return null
        return list[Math.min(pinIndex(), list.length - 1)]
      }

      // The whole panel scrolls as one (pin list, divider, excerpt) via
      // an outer scrollbox: the session-panel host provides none, and
      // <code> segments were effectively the only scrollable part —
      // <markdown> table segments overflowed past the panel bottom.
      // Reset to the top whenever the selection changes.
      let scrollBox: any = null
      createEffect(
        on(selected, () => {
          if (scrollBox) scrollBox.scrollTop = 0
        }),
      )

      return (
        <scrollbox
          ref={(r: any) => (scrollBox = r)}
          flexGrow={1}
          minHeight={0}
          horizontalScrollbarOptions={{ visible: false }}
        >
          <box flexDirection="column" flexShrink={0}>
            <text fg={context.theme.text.base}>Org pins — j/k or click navigate, f fullscreen, q close</text>
            {pins().map((pin, i) => (
              <box onMouseDown={pinMouseDown(i, false)}>
                <text fg={context.theme.text.base} selectable={false}>
                  {(i === pinIndex() ? "▸ " : "  ") + pinLabel(pin, 0)}
                </text>
              </box>
            ))}
            <text fg={context.theme.text.base}>
              {"─".repeat(Math.max(10, props.panel?.width || 72))}
            </text>
            {selected() ? <PinExcerpt pin={selected() as Pin} width={props.panel?.width} /> : null}
          </box>
        </scrollbox>
      )
    }

    const unregisterSlot = context.ui.slot({
      append: "sidebar.content",
      render: () => {
        const pins = state.pins as Pin[]
        if (pins.length === 0) return null
        return (
          <box flexDirection="column">
            <text fg={context.theme.text.base}>Org pins</text>
            {pins.map((pin, i) => (
              <box onMouseDown={pinMouseDown(i, true)}>
                <text fg={context.theme.text.base} selectable={false}>
                  • {pinLabel(pin)}
                </text>
              </box>
            ))}
          </box>
        )
      },
    })

    const unregisterPanel = context.ui.slot({
      append: "session.panel",
      render: (panel: any) => (
        <Show when={panel.name === "orgmcp.pins"}>
          <PinsPanel panel={panel} />
        </Show>
      ),
    })

    context.keymap.layer(() => ({
      mode: "global",
      commands: [
        {
          id: "orgmcp.pin",
          title: "Org MCP: Pin item by UID",
          palette: true,
          slash: { name: "orgpin", arguments: true },
          run: async (input?: string) => {
            const parts = (input ?? "").trim().split(/\s+/).filter(Boolean)
            let uid = parts[0]
            let path = parts[1]
            if (!uid) {
              uid = await context.ui.dialog.prompt({
                title: "Pin org item",
                placeholder: "UID, e.g. aaaa1111 or aaaa1111.b0",
              })
            }
            if (!uid) return
            if (!path) {
              const answer = await context.ui.dialog.prompt({
                title: "Org/Markdown file",
                placeholder: `${workspaceDir}/.tasks.org`,
              })
              if (answer === undefined) return
              path = answer.trim() || `${workspaceDir}/.tasks.org`
            }
            const pin = normalizePin({ path, uid })
            if (!resolvePin(pin)) {
              context.ui.toast.show({
                message: `org-mcp item failed for ${uid} in ${pin.path} (is org-mcp on PATH?)`,
                variant: "error",
              })
              return
            }
            const pins = readPinsFile()
            if (!pins.some((p) => p.path === pin.path && p.uid === pin.uid)) {
              pins.push(pin)
              writePinsFile(pins)
            }
            await syncFromFile(true)
            context.ui.toast.show({ message: `Pinned ${uid}`, variant: "success" })
          },
        },
        {
          id: "orgmcp.unpin",
          title: "Org MCP: Unpin item by UID",
          palette: true,
          slash: { name: "orgunpin", arguments: true },
          run: async (input?: string) => {
            let uid = (input ?? "").trim()
            if (!uid) {
              uid =
                (await context.ui.dialog.prompt({
                  title: "Unpin org item",
                  placeholder: "UID",
                })) ?? ""
            }
            if (!uid) return
            const pins = readPinsFile()
            const kept = pins.filter((p) => p.uid !== uid)
            if (kept.length === pins.length) {
              context.ui.toast.show({ message: `UID ${uid} was not pinned`, variant: "error" })
              return
            }
            writePinsFile(kept)
            await syncFromFile(true)
            context.ui.toast.show({ message: `Unpinned ${uid}`, variant: "success" })
          },
        },
        {
          id: "orgmcp.pins.open",
          title: "Org MCP: Open pinned items",
          palette: true,
          slash: { name: "orgpins" },
          run: () => {
            cache.clear()
            if (!context.ui.panel.open("orgmcp.pins")) {
              context.ui.toast.show({ message: "Open the pins panel from a session view", variant: "error" })
            }
          },
        },
        {
          id: "orgmcp.pins.refresh",
          title: "Org MCP: Refresh pinned items",
          palette: true,
          slash: { name: "orgpinsrefresh" },
          run: async () => {
            cache.clear()
            await syncFromFile(true)
            context.ui.toast.show({
              message: `Org pins refreshed (org grammar: ${orgParserReady ? "ok" : orgError || "failed"}, style: ${styleSource})`,
              variant: "success",
            })
          },
        },
      ],
      bindings: ["orgmcp.pin", "orgmcp.unpin", "orgmcp.pins.open", "orgmcp.pins.refresh"],
    }))

    return () => {
      watcher?.close()
      if (typeof unregisterSlot === "function") unregisterSlot()
      if (typeof unregisterPanel === "function") unregisterPanel()
      if (syntaxStyle) {
        void context.renderer.idle().then(() => {
          try {
            syntaxStyle.destroy()
          } catch {}
        })
      }
    }
  },
})
