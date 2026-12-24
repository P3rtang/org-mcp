local M = {}

local config = {
  binary = "org-mcp",
  limit = 10,
  embedding_method = "depth1",
  rerank = false,
  auto_index = true,
}

local basket = {}
local selected = {}
local load_warnings = {}
local search_cache = {}
local last_search_query = nil
local max_search_cache_entries = 32

local function clear_search_cache()
  search_cache = {}
end

local function search_cache_key(query, options)
  return table.concat({
    query,
    tostring(options.limit),
    options.embedding_method,
    options.rerank and "rerank" or "norerank",
  }, "\0")
end

local function search_cache_put(key, value)
  local count = 0
  for _ in pairs(search_cache) do
    count = count + 1
  end
  if count >= max_search_cache_entries then
    search_cache = {}
  end
  search_cache[key] = value
end

local function is_load_warning(warning)
  return tostring(warning or ""):match("^%s*[Ss]kipped%s") ~= nil
end

local function split_load_warnings(warnings)
  local load, other = {}, {}
  for _, warning in ipairs(warnings or {}) do
    if is_load_warning(warning) then
      load[#load + 1] = warning
    else
      other[#other + 1] = warning
    end
  end
  return load, other
end

local function is_supported(path)
  local ext = path and path:match("%.([^./\\]+)$")
  if not ext then
    return false
  end
  ext = ext:lower()
  return ext == "org" or ext == "md" or ext == "markdown"
end

local function is_directory(path)
  return path ~= nil and path ~= "" and vim.fn.isdirectory(path) == 1
end

local function is_supported_basket_entry(path)
  return is_supported(path) or is_directory(path)
end

local function normalize(path)
  if not path or path == "" then
    return nil
  end
  local abs = vim.fn.fnamemodify(path, ":p")
  if #abs > 1 and abs:sub(-1) == "/" then
    abs = abs:sub(1, -2)
  end
  return abs
end

local function abs_inside(path, root)
  if path == root then
    return true
  end
  if root:sub(-1) ~= "/" then
    root = root .. "/"
  end
  return path:sub(1, #root) == root
end

local function display_path(path)
  local cwd = normalize(vim.fn.getcwd()) or vim.fn.getcwd()
  if path == cwd then
    return "."
  end
  if abs_inside(path, cwd) then
    return path:sub(#cwd + 2)
  end
  return path
end

local function truncate_display_left(text, max_width)
  if max_width <= 0 then
    return ""
  end
  if vim.fn.strdisplaywidth(text) <= max_width then
    return text
  end
  if max_width == 1 then
    return "…"
  end
  local ellipsis = "…"
  local budget = max_width - vim.fn.strdisplaywidth(ellipsis)
  local chars = vim.fn.split(text, "\\zs")
  local kept = {}
  local used = 0
  for i = #chars, 1, -1 do
    local width = vim.fn.strdisplaywidth(chars[i])
    if used + width > budget then
      break
    end
    used = used + width
    table.insert(kept, 1, chars[i])
  end
  return ellipsis .. table.concat(kept)
end

local function notify(message, level)
  vim.notify("org-mcp: " .. message, level or vim.log.levels.INFO)
end

local function add_to_basket(path)
  local abs = normalize(path)
  if not abs or not is_supported_basket_entry(abs) or selected[abs] then
    return false
  end
  selected[abs] = true
  basket[#basket + 1] = abs
  table.sort(basket)
  clear_search_cache()
  return true
end

local function remove_from_basket(path)
  local abs = normalize(path) or path
  if not selected[abs] then
    return false
  end
  selected[abs] = nil
  for index, item in ipairs(basket) do
    if item == abs then
      table.remove(basket, index)
      break
    end
  end
  clear_search_cache()
  return true
end

local function toggle_in_basket(path)
  local abs = normalize(path)
  if not abs then
    return false
  end
  if selected[abs] then
    remove_from_basket(abs)
    return false
  end
  return add_to_basket(abs)
end

-- list_directory returns browser entries for dir: an optional parent entry
-- ('..') first, a selectable current-dir entry ('.'), then directories
-- (skipping hidden/node_modules) and supported files.
local function list_directory(dir)
  local entries = {}
  local parent = vim.fn.fnamemodify(dir, ":h")
  if parent ~= "" and parent ~= dir then
    entries[#entries + 1] = {
      kind = "parent",
      name = "..",
      path = parent,
    }
  end
  local current = normalize(dir)
  if current then
    entries[#entries + 1] = {
      kind = "directory",
      name = ".",
      path = current,
    }
  end
  local dirs, files = {}, {}
  local ok, iter = pcall(vim.fs.dir, dir)
  if ok and type(iter) == "function" then
    for name, kind in iter do
      local abs = normalize(dir .. "/" .. name)
      if not abs then
        -- Skip entries we cannot normalize.
      elseif kind == "directory" or (kind == "link" and is_directory(abs)) then
        if not name:match("^%.") and name ~= "node_modules" then
          dirs[#dirs + 1] = { kind = "directory", name = name, path = abs }
        end
      elseif kind == "file" and is_supported(name) then
        files[#files + 1] = { kind = "file", name = name, path = abs }
      end
    end
  end
  table.sort(dirs, function(a, b) return a.name:lower() < b.name:lower() end)
  table.sort(files, function(a, b) return a.name:lower() < b.name:lower() end)
  for _, entry in ipairs(dirs) do
    entries[#entries + 1] = entry
  end
  for _, entry in ipairs(files) do
    entries[#entries + 1] = entry
  end
  return entries
end

local function run_cli(args, input)
  local command = { config.binary }
  vim.list_extend(command, args)
  local output = vim.fn.system(command, input)
  local code = vim.v.shell_error
  if code ~= 0 then
    local detail = vim.trim(output or "")
    if detail == "" then
      detail = "command failed with exit code " .. tostring(code)
    end
    error(detail, 0)
  end
  return output
end

local function decode_json(text)
  local ok, decoded = pcall(vim.json.decode, text)
  if not ok then
    error("could not parse org-mcp JSON output: " .. tostring(decoded), 0)
  end
  return decoded
end

local function telescope()
  local ok_pickers, pickers = pcall(require, "telescope.pickers")
  if not ok_pickers then
    notify("telescope.nvim is required; install it to use :OrgMcpBasket and :OrgMcpSearch", vim.log.levels.ERROR)
    return nil
  end
  local ok_finders, finders = pcall(require, "telescope.finders")
  local ok_conf, conf = pcall(require, "telescope.config")
  local ok_actions, actions = pcall(require, "telescope.actions")
  local ok_state, action_state = pcall(require, "telescope.actions.state")
  local ok_sorters, sorters = pcall(require, "telescope.sorters")
  local ok_previewers, previewers = pcall(require, "telescope.previewers")
  local ok_preview_utils, preview_utils = pcall(require, "telescope.previewers.utils")
  if not (ok_finders and ok_conf and ok_actions and ok_state and ok_sorters and ok_previewers and ok_preview_utils) then
    notify("telescope.nvim failed to load", vim.log.levels.ERROR)
    return nil
  end
  return {
    pickers = pickers,
    finders = finders,
    conf = conf.values,
    actions = actions,
    action_state = action_state,
    sorters = sorters,
    previewers = previewers,
    preview_utils = preview_utils,
  }
end

local result_preview_ns = vim.api.nvim_create_namespace("org_mcp_result_preview")

local function make_previewer(title, lines_for)
  return {
    title = function()
      return title
    end,
    teardown = function() end,
    preview = function(_, entry, status)
      local winid = status and status.layout and status.layout.preview and status.layout.preview.winid
      if not winid or not vim.api.nvim_win_is_valid(winid) then
        return
      end
      local bufnr = vim.api.nvim_win_get_buf(winid)
      local lines = lines_for(entry)
      if not lines or #lines == 0 then
        lines = { "" }
      end
      vim.bo[bufnr].modifiable = true
      vim.api.nvim_buf_set_lines(bufnr, 0, -1, false, lines)
      vim.bo[bufnr].modifiable = false
      vim.bo[bufnr].filetype = "text"
    end,
  }
end

local function basket_preview_lines(current_dir)
  local lines = { "Current: " .. display_path(current_dir), "", "Selected basket (" .. #basket .. ")", "" }
  if #basket == 0 then
    lines[#lines + 1] = "(empty)"
    return lines
  end
  for _, path in ipairs(basket) do
    lines[#lines + 1] = display_path(path)
  end
  return lines
end

local function input_query(prompt, callback)
  vim.ui.input({ prompt = prompt }, function(input)
    if input and vim.trim(input) ~= "" then
      callback(vim.trim(input))
    end
  end)
end

function M.open_basket_picker(on_close)
  local t = telescope()
  if not t then
    return
  end
  local current_dir = normalize(vim.fn.getcwd())
  local pending_index = false
  local picker

  local function make_finder(dir)
    return t.finders.new_table({
      results = list_directory(dir),
      entry_maker = function(entry)
        local marker = ""
        if entry.kind ~= "parent" then
          marker = selected[entry.path] and "[x] " or "[ ] "
        end
        local suffix = entry.kind == "directory" and entry.name ~= "." and "/" or ""
        return {
          value = entry,
          display = marker .. entry.name .. suffix,
          ordinal = entry.name .. suffix,
          path = entry.path,
          kind = entry.kind,
        }
      end,
    })
  end

  local function refresh_browser(new_dir)
    if new_dir and new_dir ~= "" then
      current_dir = normalize(new_dir) or current_dir
    end
    if picker then
      picker:refresh(make_finder(current_dir))
      if picker.refresh_previewer then
        pcall(picker.refresh_previewer, picker)
      end
    end
  end

  local function go_parent()
    local parent = vim.fn.fnamemodify(current_dir, ":h")
    if parent == "" or parent == current_dir then
      return
    end
    refresh_browser(parent)
  end

  local function toggle_current()
    local current = t.action_state.get_selected_entry()
    if not current or current.kind == "parent" then
      return
    end
    local path = current.path or (current.value and current.value.path)
    if not path then
      return
    end
    if toggle_in_basket(path) then
      pending_index = true
    end
    refresh_browser(current_dir)
  end

  local function open_or_toggle()
    local current = t.action_state.get_selected_entry()
    if not current then
      return
    end
    if current.kind == "directory" or current.kind == "parent" then
      if current.name == "." then
        toggle_current()
      else
        refresh_browser(current.path)
      end
      return
    end
    toggle_current()
  end

  picker = t.pickers.new({}, {
    prompt_title = "Org MCP basket browser - Tab toggle, Enter open/toggle, C-h parent, Esc close",
    default_selection_index = 2,
    finder = make_finder(current_dir),
    sorter = t.conf.generic_sorter({}),
    previewer = make_previewer("Selected basket", function()
      return basket_preview_lines(current_dir)
    end),
    layout_config = { width = 0.9, height = 0.8, preview_width = 0.4 },
    attach_mappings = function(prompt_bufnr, map)
      local function close()
        t.actions.close(prompt_bufnr)
        local function finish()
          if on_close then
            local callback = on_close
            on_close = nil
            callback()
          end
        end
        if pending_index and config.auto_index ~= false then
          pending_index = false
          vim.defer_fn(function()
            M.index_basket()
            finish()
          end, 10)
        else
          finish()
        end
      end

      map("i", "<Tab>", toggle_current)
      map("n", "<Tab>", toggle_current)
      map("i", "<CR>", open_or_toggle)
      map("n", "<CR>", open_or_toggle)
      map("i", "<C-h>", go_parent)
      map("n", "<C-h>", go_parent)
      map("i", "<Esc>", function()
        close()
      end)
      map("n", "<Esc>", function()
        close()
      end)
      return true
    end,
  })
  picker:find()
end

function M.list_basket()
  if #basket == 0 then
    notify("basket is empty")
    return
  end
  local lines = {}
  for _, path in ipairs(basket) do
    lines[#lines + 1] = display_path(path)
  end
  notify(table.concat(lines, "\n"))
end

function M.clear_basket()
  basket = {}
  selected = {}
  load_warnings = {}
  search_cache = {}
  last_search_query = nil
  notify("basket cleared")
end

function M.show_warnings()
  if #load_warnings == 0 then
    notify("no indexing warnings")
    return
  end
  notify(table.concat(load_warnings, "\n"), vim.log.levels.WARN)
end

function M.add_current()
  local name = vim.api.nvim_buf_get_name(0)
  if name == "" or not is_supported(name) then
    notify("current buffer is not an .org, .md, or .markdown file", vim.log.levels.WARN)
    return
  end
  if add_to_basket(name) then
    notify("added " .. display_path(normalize(name)))
    if config.auto_index ~= false then
      vim.defer_fn(function()
        M.index_basket()
      end, 10)
    end
  else
    notify("already in basket")
  end
end

function M.add_dir(dir)
  if not dir or vim.trim(dir) == "" then
    dir = vim.fn.inputdir("Org MCP directory: ", vim.fn.getcwd(), "dir")
  end
  if not dir or vim.trim(dir) == "" then
    return
  end
  local abs = normalize(vim.trim(dir))
  if not abs or not is_directory(abs) then
    notify("not a directory: " .. tostring(dir), vim.log.levels.WARN)
    return
  end
  if add_to_basket(abs) then
    notify("added directory " .. display_path(abs))
    if config.auto_index ~= false then
      vim.defer_fn(function()
        M.index_basket()
      end, 10)
    end
  else
    notify("already in basket")
  end
end

function M.index_basket()
  if #basket == 0 then
    notify("basket is empty; use :OrgMcpBasket or :OrgMcpBasketAdd first", vim.log.levels.WARN)
    return
  end
  notify("embedding " .. #basket .. " file(s)...")
  local ok, output = pcall(run_cli, { "embed", "--json", "--paths-from", "-" }, table.concat(basket, "\n") .. "\n")
  if not ok then
    notify(tostring(output), vim.log.levels.ERROR)
    return
  end
  local decoded_ok, decoded = pcall(decode_json, output)
  if not decoded_ok then
    notify(tostring(decoded), vim.log.levels.ERROR)
    return
  end
  local files = decoded.files or {}
  local generated, reused = 0, 0
  for _, file in ipairs(files) do
    generated = generated + (tonumber(file.generated) or 0)
    reused = reused + (tonumber(file.reused) or 0)
  end
  notify(string.format("indexed %d file(s): %d generated, %d reused", #files, generated, reused))
  search_cache = {}
  load_warnings = decoded.warnings or {}
  if #load_warnings > 0 then
    notify(table.concat(load_warnings, "\n") .. "\n(see :OrgMcpWarnings)", vim.log.levels.WARN)
  end
end

local function resolve_search_options(overrides)
  overrides = overrides or {}
  local limit = tonumber(overrides.limit) or tonumber(config.limit) or 10
  if limit < 1 or math.floor(limit) ~= limit then
    limit = 10
  end
  local method = overrides.embedding_method or config.embedding_method
  if method ~= "depth1" and method ~= "node" then
    method = "depth1"
  end
  local rerank = overrides.rerank
  if rerank == nil then
    rerank = config.rerank
  end
  return { limit = limit, embedding_method = method, rerank = rerank == true }
end

local function search_args(query, format, overrides)
  local options = resolve_search_options(overrides)
  local args = {
    "search",
    "--format", format,
    "--limit", tostring(options.limit),
    "--embedding-method", options.embedding_method,
  }
  if options.rerank then
    args[#args + 1] = "--rerank"
  end
  args[#args + 1] = "--paths-from"
  args[#args + 1] = "-"
  args[#args + 1] = query
  return args
end

local function with_nonempty_basket(continue_fn)
  if #basket > 0 then
    continue_fn()
    return
  end
  notify("basket is empty; choose files to include for search")
  M.open_basket_picker(function()
    if #basket == 0 then
      notify("basket is empty; search cancelled", vim.log.levels.WARN)
      return
    end
    continue_fn()
  end)
end

function M.search(query, overrides)
  with_nonempty_basket(function()
    local t = telescope()
    if not t then
      return
    end
    local options = resolve_search_options(overrides)
    local initial_query = vim.trim(query or "")
    if initial_query == "" and last_search_query then
      local cached = search_cache[search_cache_key(last_search_query, options)]
      if cached then
        initial_query = last_search_query
      end
    end
    local last_query = nil
    local current_reranked = false
    local picker

    local function make_title()
      return string.format(
        "Org MCP [top %d, %s, rerank %s] - Enter search/open, C-k topK, C-t strategy, C-r rerank",
        options.limit,
        options.embedding_method,
        options.rerank and "on" or "off"
      )
    end

    local function set_title(title)
      if picker and picker.layout and picker.layout.prompt and picker.layout.prompt.border then
        pcall(function()
          picker.layout.prompt.border:change_title(title)
        end)
      end
    end

    local function update_title()
      set_title(make_title())
    end

    local function make_finder(results)
      local left_width
      if picker and picker.results_win and vim.api.nvim_win_is_valid(picker.results_win) then
        left_width = vim.api.nvim_win_get_width(picker.results_win)
      else
        left_width = math.floor((vim.o.columns or 120) * 0.9 * 0.6)
      end
      local location_limit = math.max(8, math.floor(left_width * 0.25))
      local max_location_width = 0
      local max_score_width = 0
      for _, result in ipairs(results) do
        local location = result.relative_path ~= "" and result.relative_path or result.file or ""
        local location_text = truncate_display_left(
          string.format("%s:%d", location, tonumber(result.line) or 1),
          location_limit
        )
        max_location_width = math.max(max_location_width, vim.fn.strdisplaywidth(location_text))
        if not current_reranked then
          local score_text = string.format("%.4f", tonumber(result.score) or 0)
          max_score_width = math.max(max_score_width, #score_text)
        end
      end
      return t.finders.new_table({
        results = results,
        entry_maker = function(result)
          local location = result.relative_path ~= "" and result.relative_path or result.file
          local location_text = truncate_display_left(
            string.format("%s:%d", location or "", tonumber(result.line) or 1),
            location_limit
          )
          local location_pad = string.rep(" ", math.max(0, max_location_width - vim.fn.strdisplaywidth(location_text)))
          local display
          if current_reranked then
            display = string.format(
              "%s%s  [%s] %s",
              location_text,
              location_pad,
              result.kind or "",
              result.preview or ""
            )
          else
            local score_text = string.format("%.4f", tonumber(result.score) or 0)
            local score_pad = string.rep(" ", math.max(0, max_score_width - #score_text))
            display = string.format(
              "%s%s  %s%s  [%s] %s",
              score_text,
              score_pad,
              location_text,
              location_pad,
              result.kind or "",
              result.preview or ""
            )
          end
          return {
            value = result,
            display = display,
            ordinal = tostring(result.preview or "") .. " " .. tostring(location or ""),
            filename = result.file,
            lnum = tonumber(result.line) or 1,
          }
        end,
      })
    end

    local function refresh_results(results, reranked)
      current_reranked = reranked
      if picker then
        picker:refresh(make_finder(results))
        if picker.refresh_previewer then
          pcall(picker.refresh_previewer, picker)
        end
      end
    end

    local function run_search(search_query, busy_title)
      search_query = vim.trim(search_query or "")
      if search_query == "" then
        return
      end
      local cache_key = search_cache_key(search_query, options)
      local cached = search_cache[cache_key]
      if cached then
        last_query = search_query
        last_search_query = search_query
        refresh_results(cached.results, cached.reranked)
        if #cached.results == 0 then
          notify("no matching items")
        end
        return
      end
      if busy_title then
        set_title(busy_title)
        pcall(vim.cmd, "redraw")
      end
      local ok, output = pcall(run_cli, search_args(search_query, "json", options), table.concat(basket, "\n") .. "\n")
      update_title()
      if not ok then
        notify(tostring(output), vim.log.levels.ERROR)
        return
      end
      local decoded_ok, decoded = pcall(decode_json, output)
      if not decoded_ok then
        notify(tostring(decoded), vim.log.levels.ERROR)
        return
      end
      local skipped_warnings, search_warnings = split_load_warnings(decoded.warnings)
      if #skipped_warnings > 0 then
        load_warnings = skipped_warnings
      end
      if #search_warnings > 0 then
        notify(table.concat(search_warnings, "\n"), vim.log.levels.WARN)
      end
      last_query = search_query
      last_search_query = search_query
      local results = decoded.results or {}
      local reranked = decoded.reranked == true
      search_cache_put(cache_key, { results = results, reranked = reranked })
      refresh_results(results, reranked)
      if #results == 0 then
        notify("no matching items")
      end
    end

    local function make_result_previewer()
      return t.previewers.new_buffer_previewer({
        title = "Result file preview",
        define_preview = function(self, entry)
          local bufnr = self.state.bufnr
          if not bufnr or not vim.api.nvim_buf_is_valid(bufnr) or not entry then
            return
          end
          local result = entry.value or {}
          local path = result.file or entry.filename or ""
          local info = {}
          if current_reranked then
            info[#info + 1] = string.format("kind: %s", result.kind or "")
          else
            info[#info + 1] = string.format("score: %.4f  kind: %s", tonumber(result.score) or 0, result.kind or "")
          end
          info[#info + 1] = string.format(
            "location: %s:%d",
            result.relative_path or result.file or "",
            tonumber(result.line) or 1
          )
          if result.preview and result.preview ~= "" then
            info[#info + 1] = "preview: " .. result.preview
          end
          info[#info + 1] = string.rep("─", 48)

          local file_lines = {}
          if path ~= "" then
            local ok, read = pcall(vim.fn.readfile, path)
            if ok then
              file_lines = read
            else
              file_lines = { "(could not read " .. path .. ")" }
            end
          end
          local lines = {}
          for _, line in ipairs(info) do
            lines[#lines + 1] = line
          end
          for _, line in ipairs(file_lines) do
            lines[#lines + 1] = line
          end
          if #lines == #info then
            lines[#lines + 1] = "(empty file)"
          end
          local info_count = #info

          vim.bo[bufnr].modifiable = true
          vim.api.nvim_buf_set_lines(bufnr, 0, -1, false, lines)
          local ft = path ~= "" and vim.filetype.match({ filename = path }) or nil
          if ft and ft ~= "" then
            vim.bo[bufnr].filetype = ft
            pcall(t.preview_utils.highlighter, bufnr, ft, { preview = { treesitter = true } })
          else
            vim.bo[bufnr].filetype = "text"
          end
          vim.bo[bufnr].modifiable = false

          local source_line = math.max(1, tonumber(result.line) or 1)
          local target_line = math.min(#lines, info_count + source_line)
          vim.schedule(function()
            if not vim.api.nvim_buf_is_valid(bufnr) then
              return
            end
            pcall(vim.api.nvim_buf_clear_namespace, bufnr, result_preview_ns, 0, -1)
            pcall(vim.hl.range, bufnr, result_preview_ns, "TelescopePreviewLine", { target_line - 1, 0 }, { target_line - 1, -1 })
            local winid = self.state.winid
            if winid and vim.api.nvim_win_is_valid(winid) then
              pcall(vim.api.nvim_win_set_cursor, winid, { target_line, 0 })
            end
          end)
        end,
        get_buffer_by_name = function(_, entry)
          local result = entry and entry.value or {}
          return string.format("%s:%s:%s", result.file or "", tostring(result.line or 1), tostring(result.uid or ""))
        end,
      })
    end

    picker = t.pickers.new({}, {
      prompt_title = make_title(),
      finder = make_finder({}),
      sorter = t.sorters.empty(),
      previewer = make_result_previewer(),
      layout_config = { width = 0.9, height = 0.8, preview_width = 0.4 },
      attach_mappings = function(prompt_bufnr, map)
        local function open_result()
          local entry = t.action_state.get_selected_entry()
          local path = entry and (entry.filename or (entry.value and entry.value.file))
          local line = entry and (entry.lnum or (entry.value and entry.value.line)) or 1
          t.actions.close(prompt_bufnr)
          if path and path ~= "" then
            vim.cmd("edit " .. vim.fn.fnameescape(path))
            pcall(vim.api.nvim_win_set_cursor, 0, { math.max(1, tonumber(line) or 1), 0 })
          end
        end

        local function on_enter()
          local current_query = vim.trim(picker:_get_prompt() or "")
          if current_query == "" then
            return
          end
          if current_query ~= last_query or not t.action_state.get_selected_entry() then
            run_search(current_query, "Org MCP: Searching...")
            return
          end
          open_result()
        end

        local function rerun_with(new_limit, new_method, new_rerank, busy_title)
          options.limit = new_limit
          options.embedding_method = new_method
          options.rerank = new_rerank
          config.limit = new_limit
          config.embedding_method = new_method
          config.rerank = new_rerank
          update_title()
          local current_query = vim.trim(picker:_get_prompt() or last_query or "")
          if current_query ~= "" then
            run_search(current_query, busy_title or "Org MCP: Searching...")
          end
        end

        local function change_top_k()
          vim.ui.input({ prompt = "Top K results: ", default = tostring(options.limit) }, function(input)
            if not input or vim.trim(input) == "" then
              return
            end
            local limit = tonumber(vim.trim(input))
            if not limit or limit < 1 or math.floor(limit) ~= limit then
              notify("top K must be a positive integer", vim.log.levels.WARN)
              return
            end
            rerun_with(limit, options.embedding_method, options.rerank, "Org MCP: Searching (top " .. tostring(limit) .. ")...")
          end)
        end

        local function toggle_strategy()
          local method = options.embedding_method == "node" and "depth1" or "node"
          rerun_with(options.limit, method, options.rerank, "Org MCP: Searching (" .. method .. ")...")
        end

        local function toggle_rerank()
          rerun_with(options.limit, options.embedding_method, not options.rerank, "Org MCP: Reranking...")
        end

        map("i", "<CR>", on_enter)
        map("n", "<CR>", on_enter)
        map("i", "<C-k>", change_top_k)
        map("n", "<C-k>", change_top_k)
        map("i", "<C-t>", toggle_strategy)
        map("n", "<C-t>", toggle_strategy)
        map("i", "<C-r>", toggle_rerank)
        map("n", "<C-r>", toggle_rerank)
        return true
      end,
    })
    picker:find()
    if initial_query ~= "" then
      picker:reset_prompt(initial_query)
      run_search(initial_query, "Org MCP: Searching...")
    end
  end)
end

function M.quickfix(query)
  with_nonempty_basket(function()
    if not query or vim.trim(query) == "" then
      input_query("Org MCP quickfix search: ", function(input)
        M.quickfix(input)
      end)
      return
    end
    query = vim.trim(query)
    local ok, output = pcall(run_cli, search_args(query, "quickfix"), table.concat(basket, "\n") .. "\n")
    if not ok then
      notify(tostring(output), vim.log.levels.ERROR)
      return
    end
    local items = {}
    local normalized = (output or ""):gsub("\r\n", "\n")
    for line in (normalized .. "\n"):gmatch("(.-)\n") do
      if line ~= "" then
        local file, lnum, text = line:match("^(.-):(%d+):(.*)$")
        if file then
          items[#items + 1] = {
            filename = file,
            lnum = tonumber(lnum),
            text = text,
          }
        end
      end
    end
    if #items == 0 then
      notify("no results")
      return
    end
    vim.fn.setqflist({}, "r", {
      title = "Org MCP: " .. query,
      items = items,
    })
    vim.cmd("copen")
  end)
end

function M.setup(opts)
  config = vim.tbl_deep_extend("force", config, opts or {})

  local function command(name, callback, description, nargs)
    vim.api.nvim_create_user_command(name, callback, {
      desc = description,
      nargs = nargs or 0,
      force = true,
    })
  end

  command("OrgMcpBasket", function()
    M.open_basket_picker()
  end, "Open the Org MCP Telescope basket picker")
  command("OrgMcpBasketList", function()
    M.list_basket()
  end, "List the current Org MCP basket")
  command("OrgMcpBasketAdd", function()
    M.add_current()
  end, "Add the current buffer to the Org MCP basket")
  command("OrgMcpBasketAddDir", function(args)
    M.add_dir(args.args)
  end, "Add a directory (recursive .org/.md/.markdown search) to the Org MCP basket", "?")
  command("OrgMcpBasketClear", function()
    M.clear_basket()
  end, "Clear the Org MCP basket")
  command("OrgMcpIndex", function()
    M.index_basket()
  end, "Generate/update embeddings for the Org MCP basket")
  command("OrgMcpWarnings", function()
    M.show_warnings()
  end, "Show indexing warnings for the Org MCP basket")
  command("OrgMcpTopK", function(args)
    local function apply(value)
      local limit = tonumber(vim.trim(value or ""))
      if not limit or limit < 1 or math.floor(limit) ~= limit then
        notify("top K must be a positive integer", vim.log.levels.WARN)
        return
      end
      config.limit = limit
      notify("top K set to " .. tostring(limit))
    end
    if args.args and vim.trim(args.args) ~= "" then
      apply(args.args)
    else
      vim.ui.input({ prompt = "Top K results: ", default = tostring(config.limit) }, function(input)
        if input and vim.trim(input) ~= "" then
          apply(input)
        end
      end)
    end
  end, "Set default Top K results for the Org MCP basket search", "?")
  command("OrgMcpStrategy", function(args)
    local function apply(value)
      value = vim.trim(value or ""):lower()
      if value ~= "depth1" and value ~= "node" then
        notify("strategy must be depth1 or node", vim.log.levels.WARN)
        return
      end
      config.embedding_method = value
      notify("embedding strategy set to " .. value)
    end
    if args.args and vim.trim(args.args) ~= "" then
      apply(args.args)
    else
      vim.ui.select({ "depth1", "node" }, {
        prompt = "Embedding strategy: ",
        format_item = function(item)
          if item == "depth1" then
            return "depth1 (items with children: own + direct children)"
          end
          return "node (all items, own content only)"
        end,
      }, function(choice)
        if choice then
          apply(choice)
        end
      end)
    end
  end, "Set embedding strategy (depth1 or node) for the Org MCP basket search", "?")
  command("OrgMcpRerank", function(args)
    local function apply(value)
      value = vim.trim(value or ""):lower()
      local enabled
      if value == "on" or value == "true" or value == "enable" then
        enabled = true
      elseif value == "off" or value == "false" or value == "disable" then
        enabled = false
      else
        notify("rerank must be on or off", vim.log.levels.WARN)
        return
      end
      config.rerank = enabled
      notify("rerank " .. (enabled and "enabled" or "disabled"))
    end
    if args.args and vim.trim(args.args) ~= "" then
      apply(args.args)
    else
      vim.ui.select({ "on", "off" }, {
        prompt = "Rerank search results: ",
        format_item = function(item)
          return item == "on" and "on (reorder a wider shortlist)" or "off (embedding order)"
        end,
      }, function(choice)
        if choice then
          apply(choice)
        end
      end)
    end
  end, "Enable/disable semantic reranking for Org MCP basket searches", "?")
  command("OrgMcpSearch", function(args)
    M.search(args.args)
  end, "Search the Org MCP basket with Telescope", "*")
  command("OrgMcpQuickfix", function(args)
    M.quickfix(args.args)
  end, "Search the Org MCP basket into the quickfix list", "*")
end

return M
