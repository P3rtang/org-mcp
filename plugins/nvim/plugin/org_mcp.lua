if vim.g.loaded_org_mcp_search then
  return
end
vim.g.loaded_org_mcp_search = true
require("org_mcp").setup()
