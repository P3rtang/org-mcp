import { Plugin } from "@opencode/plugin/tui"
import { spawnSync } from "node:child_process"
import { mkdirSync, readFileSync, renameSync, statSync, watch, writeFileSync } from "node:fs"
import { homedir } from "node:os"
import { basename, dirname, isAbsolute, join } from "node:path"

// Org MCP pins: pinned Org/Markdown item UIDs rendered in the session
// sidebar, so key tasks stay visible and referenceable across a long
// OpenCode session.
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
  parent_uid: string
  path: string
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
  setup(context) {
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
        const pins = state.pins as Pin[]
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
              context.ui.toast.show({ message: `UID ${uid} was not pinned`, variant: "info" })
              return
            }
            writePinsFile(kept)
            await syncFromFile(true)
            context.ui.toast.show({ message: `Unpinned ${uid}`, variant: "success" })
          },
        },
        {
          id: "orgmcp.pins.refresh",
          title: "Org MCP: Refresh pinned items",
          palette: true,
          slash: { name: "orgpins" },
          run: async () => {
            cache.clear()
            await syncFromFile(true)
            context.ui.toast.show({ message: "Org pins refreshed", variant: "success" })
          },
        },
      ],
      bindings: ["orgmcp.pin", "orgmcp.unpin", "orgmcp.pins.refresh"],
    }))

    return () => {
      watcher?.close()
      if (typeof unregisterSlot === "function") unregisterSlot()
    }
  },
})
