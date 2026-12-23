local M = {}

local config = {
  binary = "org-mcp",
  limit = 10,
  embedding_method = "depth1",
  auto_index = true,
}

local basket = {}
local selected = {}

local function is_supported(path)
  local ext = path and path:match("%.([^./\\]+)$")
  if not ext then
    return false
  end
  ext = ext:lower()
  return ext == "org" or ext == "md" or ext == "markdown"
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
  local cwd = vim.fn.getcwd()
  if abs_inside(path, cwd) then
    return path:sub(#cwd + 2)
  end
  return path
end

local function notify(message, level)
  vim.notify("org-mcp: " .. message, level or vim.log.levels.INFO)
end

local function add_to_basket(path)
  local abs = normalize(path)
  if not abs or not is_supported(abs) or selected[abs] then
    return false
  end
  selected[abs] = true
  basket[#basket + 1] = abs
  table.sort(basket)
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

local function find_supported_files(root)
  local files = {}
  local function walk(dir)
    local ok, iter = pcall(vim.fs.dir, dir)
    if not ok or type(iter) ~= "function" then
      return
    end
    for name, kind in iter do
      if kind == "directory" then
        if not name:match("^%.") and name ~= "node_modules" then
          walk(dir .. "/" .. name)
        end
      elseif kind == "file" and is_supported(name) then
        local abs = normalize(dir .. "/" .. name)
        if abs then
          files[#files + 1] = abs
        end
      end
    end
  end
  walk(root)
  table.sort(files)
  return files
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
  if not (ok_finders and ok_conf and ok_actions and ok_state) then
    notify("telescope.nvim failed to load", vim.log.levels.ERROR)
    return nil
  end
  return {
    pickers = pickers,
    finders = finders,
    conf = conf.values,
    actions = actions,
    action_state = action_state,
  }
end

local function make_previewer(title, lines_for)
  return {
    title = function()
      return title
    end,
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

local function basket_preview_lines()
  local lines = { "Selected basket (" .. #basket .. ")", "" }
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

function M.open_basket_picker()
  local t = telescope()
  if not t then
    return
  end
  local root = vim.fn.getcwd()
  local files = find_supported_files(root)
  local entries = {}
  for _, abs in ipairs(files) do
    entries[#entries + 1] = {
      path = abs,
      display_path = display_path(abs),
    }
  end

  local pending_index = false

  t.pickers.new({}, {
    prompt_title = "Org MCP basket - Tab toggles selection, Enter confirms",
    finder = t.finders.new_table({
      results = entries,
      entry_maker = function(entry)
        local marker = selected[entry.path] and "[x] " or "[ ] "
        return {
          value = entry,
          display = marker .. entry.display_path,
          ordinal = entry.display_path,
          path = entry.path,
        }
      end,
    }),
    sorter = t.conf.generic_sorter({}),
    previewer = make_previewer("Selected basket", basket_preview_lines),
    layout_config = { width = 0.9, height = 0.8, preview_width = 0.4 },
    attach_mappings = function(prompt_bufnr, map)
      local function toggle()
        local current = t.action_state.get_selected_entry()
        if not current then
          return
        end
        local path = current.path or (current.value and current.value.path)
        if not path then
          return
        end
        if toggle_in_basket(path) then
          pending_index = true
        end
        local picker = t.action_state.get_current_picker(prompt_bufnr)
        if picker then
          if picker.refresh then
            pcall(picker.refresh, picker)
          end
          if picker.refresh_previewer then
            pcall(picker.refresh_previewer, picker)
          end
        end
      end

      local function close()
        t.actions.close(prompt_bufnr)
        if pending_index and config.auto_index ~= false then
          pending_index = false
          vim.defer_fn(function()
            M.index_basket()
          end, 10)
        end
      end

      map("i", "<Tab>", toggle)
      map("n", "<Tab>", toggle)
      map("i", "<CR>", close)
      map("n", "<CR>", close)
      map("i", "<Esc>", close)
      map("n", "<Esc>", close)
      return true
    end,
  }):find()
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
  notify("basket cleared")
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
  if decoded.warnings and #decoded.warnings > 0 then
    notify(table.concat(decoded.warnings, "\n"), vim.log.levels.WARN)
  end
end

local function search_args(query, format)
  return {
    "search",
    "--format", format,
    "--limit", tostring(config.limit),
    "--embedding-method", config.embedding_method,
    "--paths-from", "-",
    query,
  }
end

function M.search(query)
  if not query or vim.trim(query) == "" then
    input_query("Org MCP semantic search: ", function(input)
      M.search(input)
    end)
    return
  end
  query = vim.trim(query)
  if #basket == 0 then
    notify("basket is empty; use :OrgMcpBasket or :OrgMcpBasketAdd first", vim.log.levels.WARN)
    return
  end
  local t = telescope()
  if not t then
    return
  end
  local ok, output = pcall(run_cli, search_args(query, "json"), table.concat(basket, "\n") .. "\n")
  if not ok then
    notify(tostring(output), vim.log.levels.ERROR)
    return
  end
  local decoded_ok, decoded = pcall(decode_json, output)
  if not decoded_ok then
    notify(tostring(decoded), vim.log.levels.ERROR)
    return
  end
  if decoded.warnings and #decoded.warnings > 0 then
    notify(table.concat(decoded.warnings, "\n"), vim.log.levels.WARN)
  end
  local results = decoded.results or {}
  if #results == 0 then
    notify("no results")
    return
  end

  t.pickers.new({}, {
    prompt_title = "Org MCP: " .. query,
    finder = t.finders.new_table({
      results = results,
      entry_maker = function(result)
        local location = result.relative_path ~= "" and result.relative_path or result.file
        return {
          value = result,
          display = string.format(
            "%.4f  %s:%d  [%s] %s",
            tonumber(result.score) or 0,
            location or "",
            tonumber(result.line) or 1,
            result.kind or "",
            result.preview or ""
          ),
          ordinal = tostring(result.preview or "") .. " " .. tostring(location or ""),
          filename = result.file,
          lnum = tonumber(result.line) or 1,
        }
      end,
    }),
    sorter = t.conf.generic_sorter({}),
    previewer = make_previewer("Result snippet", function(entry)
      local result = entry.value or {}
      local lines = {
        string.format("score: %.4f  kind: %s", tonumber(result.score) or 0, result.kind or ""),
        string.format("location: %s:%d", result.relative_path or result.file or "", tonumber(result.line) or 1),
        "",
      }
      if result.preview and result.preview ~= "" then
        lines[#lines + 1] = result.preview
        lines[#lines + 1] = ""
      end
      local snippet = result.snippet or ""
      if snippet == "" then
        lines[#lines + 1] = "(no snippet)"
      else
        local normalized = snippet:gsub("\r\n", "\n")
        for line in (normalized .. "\n"):gmatch("(.-)\n") do
          lines[#lines + 1] = line
        end
      end
      return lines
    end),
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
      map("i", "<CR>", open_result)
      map("n", "<CR>", open_result)
      return true
    end,
  }):find()
end

function M.quickfix(query)
  if not query or vim.trim(query) == "" then
    input_query("Org MCP quickfix search: ", function(input)
      M.quickfix(input)
    end)
    return
  end
  query = vim.trim(query)
  if #basket == 0 then
    notify("basket is empty; use :OrgMcpBasket or :OrgMcpBasketAdd first", vim.log.levels.WARN)
    return
  end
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
  command("OrgMcpBasketClear", function()
    M.clear_basket()
  end, "Clear the Org MCP basket")
  command("OrgMcpIndex", function()
    M.index_basket()
  end, "Generate/update embeddings for the Org MCP basket")
  command("OrgMcpSearch", function(args)
    M.search(args.args)
  end, "Search the Org MCP basket with Telescope", "*")
  command("OrgMcpQuickfix", function(args)
    M.quickfix(args.args)
  end, "Search the Org MCP basket into the quickfix list", "*")
end

return M
