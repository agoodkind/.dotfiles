local lazy = require('lazy')
local git = require('lazy.manage.git')

-- lazy.nvim installs missing plugins at startup. Its sync command also removes
-- unlisted plugins, while update can replace a checkout with a different origin.
for _, plugin in ipairs(lazy.plugins()) do
    if plugin.url and not plugin._.is_local then
        assert(plugin._.installed, 'Install failed for ' .. plugin.name)
        assert(git.get_origin(plugin.dir) == plugin.url, 'Check Git origin in ' .. plugin.dir)
        local status = vim.fn.system({ 'git', '-C', plugin.dir, 'status', '--porcelain' })
        assert(vim.v.shell_error == 0, 'Cannot read Git status in ' .. plugin.dir)
        assert(status == '', 'Preserve local changes in ' .. plugin.dir .. ' before updating')
    end
end

lazy.update({ wait = true, show = false })
for _, plugin in ipairs(lazy.plugins()) do
    for _, task in ipairs(plugin._.tasks or {}) do
        assert(not task:has_errors(), 'Plugin maintenance failed for ' .. plugin.name)
    end
end

local languages = assert(vim.g.dotfiles_parsers, 'Check the Neovim parser configuration')
local treesitter = require('nvim-treesitter')
assert(treesitter.install(languages):wait(), 'Neovim could not install all requested parsers')
assert(treesitter.update(languages):wait(), 'Neovim could not update all requested parsers')
vim.cmd.quitall()
