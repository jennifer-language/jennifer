-- SPDX-License-Identifier: LGPL-3.0-only
-- SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
--
-- Jennifer language server (`jennifer lsp`) for Neovim. Copy this file to
-- ~/.config/nvim/after/plugin/jennifer.lua (or require it from init.lua).
-- Highlighting comes from ../vim (filetype `jennifer`).

vim.filetype.add({ extension = { j = "jennifer" } })

local config = {
  name = "jennifer",
  cmd = { "jennifer", "lsp" },
  filetypes = { "jennifer" },
  root_markers = { "deck.toml", "deck.yaml", "deck.json", ".git" },
  -- Module resolution, as `jennifer lint` takes it (all optional).
  init_options = {
    -- sysmoddir = "/usr/share/jennifer/modules",
    -- include = {},
    -- vendor = "",
  },
}

if vim.lsp.config ~= nil and vim.lsp.enable ~= nil then
  -- Neovim 0.11 and later.
  vim.lsp.config("jennifer", config)
  vim.lsp.enable("jennifer")
else
  -- Neovim 0.8 to 0.10.
  vim.api.nvim_create_autocmd("FileType", {
    pattern = "jennifer",
    callback = function(args)
      local root = vim.fs.dirname(vim.fs.find(config.root_markers, { upward = true, path = vim.api.nvim_buf_get_name(args.buf) })[1])
      vim.lsp.start({ name = config.name, cmd = config.cmd, root_dir = root, init_options = config.init_options })
    end,
  })
end
