-- Lua 5.5 harness for dot-agents configuration.
--
-- The Go loader starts a fresh reference Lua 5.5 interpreter, passes this chunk
-- with -e, and writes the configuration source to stdin. The harness reads the
-- source before doing anything else, evaluates it in a restricted environment,
-- and prints the returned table as JSON. All diagnostics go to stderr.
--
-- This file is embedded with go:embed. It intentionally uses only reference
-- Lua 5.5 features and captures every host function it needs before user code
-- runs, so a configuration cannot break the harness by replacing library
-- functions.

local rawget = rawget
local rawset = rawset
local rawlen = rawlen
local next = next
local type = type
local tostring = tostring
local error = error
local pcall = pcall
local xpcall = xpcall
local setmetatable = setmetatable
local getmetatable = getmetatable
local select = select
local math_type = math.type
local math_huge = math.huge
local math_maxinteger = math.maxinteger
local math_mininteger = math.mininteger
local string_byte = string.byte
local string_char = string.char
local string_format = string.format
local string_sub = string.sub
local table_concat = table.concat
local table_sort = table.sort
local table_unpack = table.unpack
local os_getenv = os.getenv
local os_exit = os.exit
local io_read = io.read
local io_write = io.write
local io_stderr = io.stderr
local load_chunk = load
local debug_traceback = debug and debug.traceback
local utf8_len = utf8 and utf8.len

local MAX_DEPTH = 32
local MAX_VALUES = 10000
local MAX_STRING = 1024 * 1024
local MAX_TOTAL_STRING = 8 * 1024 * 1024

local NAME = os_getenv "DOT_AGENTS_LUACONFIG_NAME" or "init.lua"
local CONFIG_DIR = os_getenv "DOT_AGENTS_LUACONFIG_CONFIG_DIR" or ""
local HOME = os_getenv "DOT_AGENTS_LUACONFIG_HOME" or ""
local CWD = os_getenv "DOT_AGENTS_LUACONFIG_CWD" or ""
local VERSION = os_getenv "DOT_AGENTS_LUACONFIG_VERSION" or "dev"

-- Read stdin before evaluating anything: if the harness ever fails to compile,
-- Lua exits before reading it, and no user source can be executed as a script.
local SOURCE = io_read "a"
if type(SOURCE) ~= "string" then
  SOURCE = ""
end

local function fail(message)
  io_stderr:write(tostring(message), "\n")
  os_exit(1)
end

local function handler(err)
  if type(err) == "string" then
    return err
  end
  if debug_traceback then
    return debug_traceback(tostring(err), 2)
  end
  return tostring(err)
end

local function join(path, key)
  if path == "" then
    return tostring(key)
  end
  return path .. "." .. tostring(key)
end

local function index(path, i)
  if path == "" then
    return "[" .. tostring(i) .. "]"
  end
  return path .. "[" .. tostring(i) .. "]"
end

-- dotagents.merge: deep merge two tables into a new table. Tables are copied,
-- scalars in overrides replace base values, and cycles are rejected.
local function deep_merge(dst, src, depth, seen, path)
  if depth > MAX_DEPTH then
    error(join(path, "<merge>") .. ": table nesting exceeds " .. MAX_DEPTH, 0)
  end
  local key = nil
  while true do
    key = next(src, key)
    if key == nil then
      return
    end
    local value = rawget(src, key)
    if type(value) == "table" then
      if seen[value] then
        error(join(path, key) .. ": cyclic table reference", 0)
      end
      seen[value] = true
      local existing = rawget(dst, key)
      if type(existing) ~= "table" then
        existing = {}
        rawset(dst, key, existing)
      end
      deep_merge(existing, value, depth + 1, seen, join(path, key))
      seen[value] = nil
    else
      rawset(dst, key, value)
    end
  end
end

local function merge(base, overrides)
  if type(base) ~= "table" or type(overrides) ~= "table" then
    error("dotagents.merge: base and overrides must be tables", 2)
  end
  local ok, result = pcall(function()
    local out = {}
    deep_merge(out, base, 0, {}, "base")
    deep_merge(out, overrides, 0, {}, "overrides")
    return out
  end)
  if not ok then
    error(result, 2)
  end
  return result
end

local function dotagents_env(name)
  if type(name) ~= "string" then
    error("dotagents.env: name must be a string", 2)
  end
  local value = os_getenv(name)
  if value == nil then
    return ""
  end
  return value
end

-- JSON encoding ------------------------------------------------------------

local escapes = {
  ["\""] = "\\\"",
  ["\\"] = "\\\\",
  ["\b"] = "\\b",
  ["\f"] = "\\f",
  ["\n"] = "\\n",
  ["\r"] = "\\r",
  ["\t"] = "\\t",
}

local state = { values = 0, bytes = 0 }

local function count_value(path)
  state.values = state.values + 1
  if state.values > MAX_VALUES then
    error((path == "" and "<root>" or path) .. ": too many values (limit " .. MAX_VALUES .. ")", 0)
  end
end

local function encode_string(value, path)
  local length = rawlen(value)
  if length > MAX_STRING then
    error(path .. ": string is larger than " .. MAX_STRING .. " bytes", 0)
  end
  if utf8_len and utf8_len(value) == nil then
    error(path .. ": string must be valid UTF-8", 0)
  end
  state.bytes = state.bytes + length
  if state.bytes > MAX_TOTAL_STRING then
    error(path .. ": total string size exceeds " .. MAX_TOTAL_STRING .. " bytes", 0)
  end
  local parts = {}
  local start = 1
  for i = 1, length do
    local byte = string_byte(value, i)
    if byte < 32 or byte == 34 or byte == 92 then
      parts[#parts + 1] = string_sub(value, start, i - 1)
      parts[#parts + 1] = escapes[string_char(byte)] or string_format("\\u%04x", byte)
      start = i + 1
    end
  end
  parts[#parts + 1] = string_sub(value, start)
  return "\"" .. table_concat(parts) .. "\""
end

local function encode_number(value, path)
  if value ~= value or value == math_huge or value == -math_huge then
    error(path .. ": number must be finite", 0)
  end
  if math_type(value) == "integer" and (value < math_mininteger or value > math_maxinteger) then
    error(path .. ": integer is out of range", 0)
  end
  return tostring(value)
end

local encode

local function encode_table(value, path, depth, seen)
  if depth > MAX_DEPTH then
    error((path == "" and "<root>" or path) .. ": table nesting exceeds " .. MAX_DEPTH, 0)
  end
  if seen[value] ~= nil then
    error(path .. ": cyclic table reference (already at " .. seen[value] .. ")", 0)
  end
  seen[value] = (path == "" and "<root>" or path)
  count_value(path)

  local length = rawlen(value)
  local entries = 0
  local max_index = 0
  local has_index = false
  local has_other = false
  local key = nil
  while true do
    key = next(value, key)
    if key == nil then
      break
    end
    entries = entries + 1
    count_value(path)
    if type(key) == "number" and math_type(key) == "integer" and key >= 1 then
      has_index = true
      if key > max_index then
        max_index = key
      end
    else
      has_other = true
    end
  end

  if entries == 0 then
    seen[value] = nil
    return "{}"
  end
  if has_index and has_other then
    error((path == "" and "<root>" or path) .. ": table mixes array and object keys", 0)
  end
  if has_index then
    if max_index ~= length or entries ~= length then
      error((path == "" and "<root>" or path) .. ": array indices must be contiguous from 1", 0)
    end
    local parts = {}
    for i = 1, length do
      parts[i] = encode(rawget(value, i), index(path, i - 1), depth + 1, seen)
    end
    seen[value] = nil
    return "[" .. table_concat(parts, ",") .. "]"
  end

  local keys = {}
  key = nil
  while true do
    key = next(value, key)
    if key == nil then
      break
    end
    if type(key) ~= "string" then
      error((path == "" and "<root>" or path) .. ": object keys must be strings, got " .. type(key), 0)
    end
    keys[#keys + 1] = key
  end
  table_sort(keys)
  local parts = {}
  for i = 1, #keys do
    local field = keys[i]
    parts[i] = encode_string(field, join(path, field))
      .. ":"
      .. encode(rawget(value, field), join(path, field), depth + 1, seen)
  end
  seen[value] = nil
  return "{" .. table_concat(parts, ",") .. "}"
end

encode = function(value, path, depth, seen)
  local kind = type(value)
  if kind == "nil" then
    error((path == "" and "<root>" or path) .. ": nil cannot be represented", 0)
  elseif kind == "boolean" then
    count_value(path)
    return value and "true" or "false"
  elseif kind == "number" then
    count_value(path)
    return encode_number(value, path == "" and "<root>" or path)
  elseif kind == "string" then
    count_value(path)
    return encode_string(value, path == "" and "<root>" or path)
  elseif kind == "table" then
    return encode_table(value, path, depth, seen)
  end
  error((path == "" and "<root>" or path) .. ": unsupported value of type " .. kind, 0)
end

-- Sandbox ------------------------------------------------------------------

local env = {}
env._G = env
env._VERSION = "Lua 5.5"
env.type = type
env.pairs = pairs
env.ipairs = ipairs
env.next = next
env.tostring = tostring
env.tonumber = tonumber
env.error = error
env.assert = assert
env.select = select
env.pcall = pcall
env.xpcall = xpcall
env.setmetatable = setmetatable
env.getmetatable = getmetatable
env.rawget = rawget
env.rawset = rawset
env.rawequal = rawequal
env.rawlen = rawlen
env.unpack = table_unpack
env.table = table
env.string = string
env.math = math
env.utf8 = utf8
env.dotagents = {
  env = dotagents_env,
  merge = merge,
  home = HOME,
  config_dir = CONFIG_DIR,
  cwd = CWD,
  version = VERSION,
}

local function run()
  local chunk, compile_error = load_chunk(SOURCE, "@" .. NAME, "t", env)
  if not chunk then
    error(compile_error, 0)
  end
  local result = chunk()
  if type(result) ~= "table" then
    error(NAME .. " must return a table, got " .. type(result), 0)
  end
  return encode(result, "", 0, {})
end

local ok, output = xpcall(run, handler)
if not ok then
  fail(output)
end
io_write(output)