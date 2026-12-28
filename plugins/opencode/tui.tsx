import { Plugin } from "@opencode/plugin/tui"
import { spawnSync } from "node:child_process"
import { statSync } from "node:fs"

// Org MCP pins: pinned Org/Markdown item UIDs rendered in the session
// sidebar, so key tasks stay visible and referenceable across a long
// OpenCode session. Pins are stored durably in plugin storage as
// {path, uid} pairs and resolved through the `org-mcp item` CLI
// (spawned per refresh, cached by file mtime).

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
  parent_uid: string
  path: string
}

const cache = new Map<string, { mtimeMs: number; item: ResolvedItem | null }>()

function truncate(text: string, max: number): string {
  return text.length > max ? text.slice(0, max - 1) + "…" : text
}

export default Plugin.define({
  id: "org-mcp.pins.tui",
  setup(context) {
    const binary =
      typeof context.options?.binary === "string" && context.options.binary
        ? context.options.binary
        : "org-mcp"

    const [state, updatePins] = context.storage.store("pins", {
      initial: { pins: [] as Pin[] },
    })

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
        const out = spawnSync(binary, ["item", pin.uid, "--path", pin.path], {
          encoding: "utf8",
          timeout: 5000,
        })
        if (out.status === 0 && out.stdout) {
          const line = out.stdout.trim().split("\n").pop() ?? ""
          item = JSON.parse(line) as ResolvedItem
        }
      } catch {
        item = null
      }
      cache.set(key, { mtimeMs, item })
      return item
    }

    function pinLine(pin: Pin): string {
      const item = resolvePin(pin)
      if (!item) return `• ${pin.uid} (unresolved)`
      const label = `${item.status ? item.status + " " : ""}${item.preview}`
      return `• ${truncate(label, 48)} (${pin.uid})`
    }

    const unregisterSlot = context.ui.slot({
      append: "sidebar.content",
      render: () => {
        const pins = state().pins as Pin[]
        if (pins.length === 0) return null
        return (
          <box flexDirection="column">
            <text fg={context.theme.text.base}>Org pins</text>
            {pins.map((pin) => (
              <text fg={context.theme.text.base}>{pinLine(pin)}</text>
            ))}
          </box>
        )
      },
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
              const dir = context.location?.directory ?? "."
              const answer = await context.ui.dialog.prompt({
                title: "Org/Markdown file",
                placeholder: `${dir}/.tasks.org`,
              })
              if (answer === undefined) return
              path = answer.trim() || `${dir}/.tasks.org`
            }
            const pin: Pin = { path, uid }
            if (!resolvePin(pin)) {
              context.ui.toast.show({
                message: `org-mcp item failed for ${uid} in ${path} (is org-mcp on PATH?)`,
                variant: "error",
              })
              return
            }
            await updatePins((draft) => {
              draft.pins = [
                ...(draft.pins as Pin[]).filter((p) => !(p.path === pin.path && p.uid === pin.uid)),
                pin,
              ]
            })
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
            await updatePins((draft) => {
              draft.pins = (draft.pins as Pin[]).filter((p) => p.uid !== uid)
            })
            context.ui.toast.show({ message: `Unpinned ${uid}`, variant: "success" })
          },
        },
        {
          id: "orgmcp.pins.refresh",
          title: "Org MCP: Refresh pinned items",
          palette: true,
          slash: { name: "orgpins" },
          run: () => {
            cache.clear()
            context.ui.toast.show({ message: "Org pins refreshed", variant: "success" })
          },
        },
      ],
      bindings: ["orgmcp.pin", "orgmcp.unpin", "orgmcp.pins.refresh"],
    }))

    return () => {
      if (typeof unregisterSlot === "function") unregisterSlot()
    }
  },
})
