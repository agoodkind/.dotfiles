assert(vim.env.DOTFILES_NVIM_SYNC == "1")
local stage = "initial"
local function complete(next_stage)
    stage = next_stage
    vim.fn.writefile({ stage }, vim.env.HOME .. "/result")
end

package.loaded["lazy.manage.git"] = {}
package.loaded["lazy"] = {
    plugins = function()
        return { { name = "example", _ = { tasks = {
            { has_errors = function() return vim.env.FAIL_TASK == "plugin" end },
        } } } }
    end,
    update = function(opts)
        assert(opts.wait and not opts.show)
        complete("plugins")
    end,
}

vim.g.dotfiles_parsers = { "lua" }
local function parser_task(previous, name)
    return function(languages, options)
        assert(stage == previous)
        assert(vim.deep_equal(languages, { "lua" }))
        assert(not (options and options.force))
        return {
            wait = function()
                complete(name)
                return vim.env.FAIL_TASK ~= name
            end,
        }
    end
end

package.loaded["nvim-treesitter"] = {
    install = parser_task("plugins", "install"),
    update = parser_task("install", "update"),
}
