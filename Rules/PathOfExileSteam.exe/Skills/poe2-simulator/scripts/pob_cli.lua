-- Mac host adapter. PoB owns the build, import, modifiers and calculations.
package.path = "./?.lua;./lua/?.lua;./lua/?/init.lua"
package.cpath = "../?.so"
arg = {}
local json = require("dkjson")
local message = io.read("*a")
local phase, caseIndex, failure = "startup", 0
local function check(ok, code, detail)
    if not ok then
        failure = {code = code, phase = phase, caseIndex = caseIndex, field = detail}
        error(code)
    end
    return ok
end

-- Keep stdout reserved for a single JSON value. PoB logs include build text.
local write = io.write
print = function() end
io.read = function() return nil end
io.write = function() end
local open = io.open
io.open = function(name, mode)
    if (mode and mode:find("[wa+]")) or name:sub(1,1) == "/" or name:find("..",1,true) then
        return nil
    end
    return open(name, mode)
end
io.popen, os.execute, os.remove, os.rename = nil, nil, nil, nil

-- SimpleGraphic uses #@ directives. Strip only the two entry-point headers
-- in memory. Preserve line numbers and the installed upstream bytes.
local originalFile = dofile
function dofile(name)
    if name == "HeadlessWrapper.lua" or name == "Launch.lua" then
        local f = assert(io.open(name, "rb"))
        local text = f:read("*a")
        f:close()
        local source, n = text:gsub("^#@[^\n]*", "")
        check(n == 1, "POB_HEADER_MISMATCH")
        return assert(loadstring(source, "@" .. name))()
    end
    return originalFile(name)
end

local function healthy()
    check(not __mainObject__.promptMsg and build and build.calcsTab, "POB_CALLBACK_FAILED")
end

local function recalc()
    wipeGlobalCache()
    build.buildFlag = true
    runCallback("OnFrame")
    healthy()
    build.calcsTab:BuildOutput(true)
end

local function configure(config)
    local options = {}
    for _, spec in ipairs(require("Modules.ConfigOptions")) do
        if spec.var then options[spec.var] = spec end
    end
    for key, value in pairs(config) do
        local option = check(options[key], "POB_UNKNOWN_CONFIG", key)
        local valid = option.type == "check" and type(value) == "boolean"
        if option.type == "list" then
            for _, choice in ipairs(option.list) do
                if choice.val == value then valid = true end
            end
        elseif type(value) == "number" then
            valid = option.type == "float" or
                ((option.type == "count" or option.type == "integer" or option.type == "countAllowZero")
                 and value == math.floor(value))
        end
        check(valid, "POB_INVALID_CONFIG", key)
        build.configTab.input[key] = value
    end
    build.configTab:BuildModList()
    recalc()
    for key, value in pairs(config) do
        check(build.configTab.input[key] == value, "POB_CONFIG_NOT_APPLIED", key)
    end
end

local function choose(skill)
    if not skill then return end
    if skill.weaponSet then
        local items = build.itemsTab
        check(skill.weaponSet <= items:GetWeaponSetCount(build.calcsTab.mainEnv.modDB),
              "POB_WEAPON_SET_MISSING")
        items.activeItemSet.weaponSet = skill.weaponSet
        recalc()
    end
    local selected
    for i, group in ipairs(build.skillsTab.socketGroupList) do
        if group.enabled and (not skill.group or i == skill.group) then
            for j, active in ipairs(group.displaySkillList or {}) do
                local effect = active.activeEffect
                if effect.grantedEffect.name == skill.name then
                    check(not selected, "POB_SKILL_AMBIGUOUS")
                    selected = {index=i, active=j, effect=effect, group=group}
                end
            end
        end
    end
    check(selected, "POB_SKILL_NOT_FOUND")
    build.mainSocketGroup = selected.index
    selected.group.mainActiveSkill = selected.active
    local gem, effect = selected.effect.srcInstance, selected.effect.grantedEffect
    if skill.part then
        local part
        for i, value in ipairs(effect.statSets) do
            if value.label == skill.part then
                check(not part, "POB_PART_AMBIGUOUS")
                part = i
            end
        end
        check(part, "POB_PART_NOT_FOUND")
        gem.statSet = gem.statSet or {}
        gem.statSet[effect.id] = part
    end
    recalc()
end

local function supportPosition(group, spec, raw)
    -- PoB compacts the GGG list. An unoccupied first hole must never
    -- accidentally replace the support in the second physical socket.
    if not raw then return spec.socket + 2, false end
    local skill = check(raw.skills[build.mainSocketGroup], "POB_SUPPORT_GROUP_MISMATCH")
    check(#group.gemList == #skill.socketedItems + 1, "POB_SUPPORT_GROUP_MISMATCH")
    local position
    for i, linked in ipairs(skill.socketedItems) do
        check(linked.support and linked.socket ~= nil, "POB_SUPPORT_GROUP_MISMATCH")
        if linked.socket == spec.socket then
            check(not position, "POB_SUPPORT_AMBIGUOUS")
            position = i + 1
        end
    end
    if position then return position, false end
    local socket = skill.sockets and skill.sockets[spec.socket + 1]
    check(socket and socket.type == "gem", "POB_SUPPORT_SLOT_MISSING")
    return #group.gemList + 1, true
end

local function replaceSupport(spec, raw)
    local group = build.skillsTab.socketGroupList[build.mainSocketGroup]
    local position, empty = supportPosition(group, spec, raw)
    local gem = group.gemList[position]
    check(empty or (gem and gem.gemData and gem.gemData.grantedEffect.support),
          "POB_SUPPORT_SLOT_MISSING")
    local id = build.data.gemForBaseName[(spec.name .. " Support"):lower()]
    check(id and build.data.gems[id], "POB_SUPPORT_UNKNOWN")
    group.gemList[position] = {
        gemId=id, nameSpec=build.data.gems[id].name, level=1, quality=0, support=true,
        enabled=true, enableGlobal1=true, enableGlobal2=true, count=1,
    }
    build.skillsTab:ProcessSocketGroup(group)
    recalc()
    local replacement = group.gemList[position]
    for _, supported in ipairs(build.calcsTab.mainEnv.player.mainSkill.effectList) do
        if supported.srcInstance == replacement and supported.grantedEffect.support then return end
    end
    check(false, "POB_SUPPORT_NOT_APPLIED")
end

local slots = {
    Weapon="Weapon 1", Offhand="Weapon 2", Helm="Helmet", BodyArmour="Body Armour",
    Gloves="Gloves", Boots="Boots", Belt="Belt", Ring="Ring 1", Ring2="Ring 2",
    Amulet="Amulet", Ring3="Ring 3", Weapon2="Weapon 1 Swap", Offhand2="Weapon 2 Swap",
    Weapon3="Weapon 1 Set 3", Offhand3="Weapon 2 Set 3",
}

local function equip(items)
    if not items then return end
    local tab = build.itemsTab
    for _, item in ipairs(items) do
        local key = check(slots[item.inventoryId], "POB_SLOT_INVALID")
        check(tab.slots[key], "POB_SLOT_MISSING", key)
        build.importTab:ImportItem(item, key)
    end
    -- Check the final combination before Populate clears invalid selections.
    -- A base that PoB cannot identify never enters the requested slot.
    for _, item in ipairs(items) do
        local key = slots[item.inventoryId]
        local chosen = tab.items[tab.slots[key].selItemId]
        check(chosen and chosen.uniqueID == item.id, "POB_ITEM_NOT_IMPORTED", key)
        check(tab:IsItemValidForSlot(chosen, key, tab.activeItemSet), "POB_ITEM_INCOMPATIBLE", key)
    end
    tab:PopulateSlots()
    recalc()
    for _, item in ipairs(items) do
        local key = slots[item.inventoryId]
        local chosen = tab.items[tab.slots[key].selItemId]
        check(chosen and chosen.uniqueID == item.id, "POB_ITEM_NOT_IMPORTED", key)
        check(not tab.slots[key].inactive, "POB_INACTIVE_SLOT", key)
        if item.sockets then
            local count, rune = 0, 0
            for _, socket in ipairs(item.sockets) do
                if socket.type ~= "jewel" then count = count + 1 end
            end
            check(chosen.itemSocketCount == count, "POB_SOCKET_COUNT_MISMATCH", key)
            for _, child in ipairs(item.socketedItems or {}) do
                if not child.id then
                    rune = rune + 1
                    check(chosen.runes[rune] == child.baseType, "POB_RUNE_MISMATCH", key)
                end
            end
        end
    end
end

local function array()
    return setmetatable({}, {__jsontype="array"})
end

-- Upstream #2980: name-only import picks the first of identically named
-- rewards. Use the exact GGG display lines to select a native PoB effect.
local function sameStats(lines, stats)
    if type(lines) ~= "table" or #lines == 0 or #lines ~= #stats then return false end
    for i, line in ipairs(lines) do
        if type(line) ~= "string" then return false end
        local display = line:gsub("%[[^%]|]+|([^%]]+)%]", "%1"):gsub("%[([^%]]+)%]", "%1")
        if display ~= stats[i] then return false end
    end
    return true
end

local function resolveQuestChoices(passives)
    local spec = build.spec
    for id in pairs(spec.allocNodes) do
        local node = spec.tree.nodes[id]
        if node and node.isQuestReward and node.isMultipleChoiceVariant then
            local key = tostring(id)
            local source = passives.skill_overrides[key]
            local choices = {}
            for _, option in ipairs(node.options) do
                if source and option.dn == source.name then table.insert(choices, option) end
            end
            if #choices > 1 then
                local match
                for _, option in ipairs(choices) do
                    if sameStats(source.stats, option.sd) then
                        check(not match, "POB_AMBIGUOUS_QUEST_CHOICE", key)
                        match = option
                    end
                end
                check(match, "POB_AMBIGUOUS_QUEST_CHOICE", key)
                check(spec:SwitchVariantNode(id, match.effectId), "POB_QUEST_NOT_APPLIED", key)
            else
                check(#choices == 1 and spec.hashOverrides[id] and
                    spec.hashOverrides[id].variantEffectId == choices[1].effectId,
                    "POB_QUEST_NOT_APPLIED", key)
            end
        end
    end
end

local function coverage(raw, swaps)
    local missing, unallocated, unsupported, modIssues, skipped = array(), array(), array(), array(), array()
    local spec, tab = build.spec, build.itemsTab
    local allocated = 0
    for id, node in pairs(spec.allocNodes) do
        allocated = allocated + 1
        if node.extra then table.insert(unsupported, id) end
    end
    table.sort(unsupported)
    -- Items in the inventory are not necessarily allocated to a slot.
    local imported = {}
    for k, cell in pairs(tab.slots) do
        local item = tab.items[cell.selItemId]
        if item and item.uniqueID then imported[item.uniqueID] = k end
    end
    local expected = 0
    if raw then
        local function record(ids)
            for _, id in ipairs(ids) do
                expected = expected + 1
                if not spec.nodes[id] then table.insert(missing, id)
                elseif not spec.allocNodes[id] then table.insert(unallocated, id) end
            end
        end
        record(raw.passives.hashes)
        for _, ids in pairs(raw.passives.specialisations) do record(ids) end
        local replaced = {}
        for _, item in ipairs(swaps or {}) do replaced[item.inventoryId] = true end
        for _, list in ipairs({raw.equipment,raw.jewels}) do
            for _, item in ipairs(list) do
                local k = imported[item.id]
                local key = slots[item.inventoryId]
                if not replaced[item.inventoryId] and (not k or (key and k ~= key)) then
                    table.insert(skipped, item.inventoryId)
                end
            end
        end
    end
    for slot, cell in pairs(tab.slots) do
        local item = tab.items[cell.selItemId]
        if item then
            for _, field in ipairs({"implicitModLines","explicitModLines","enchantModLines","runeModLines"}) do
                for i, line in ipairs(item[field] or {}) do
                    if line.extra or not line.modList then
                        table.insert(modIssues, slot .. "." .. field .. "[" .. i .. "]")
                    end
                end
            end
        end
    end
    table.sort(modIssues)
    table.sort(skipped)
    table.sort(missing)
    table.sort(unallocated)
    return {
        allocatedNodes=allocated, suppliedIds=raw and expected or nil,
        missingIds=missing, unallocatedIds=unallocated, unparsedNodeIds=unsupported,
        unparsedItemLines=modIssues, skippedSlots=skipped,
    }
end

local summaryStats = [[
    Life LifeUnreserved LifeRegen Mana ManaUnreserved ManaRegen ManaCost ManaCostPerSecond
    Spirit SpiritUnreserved SpiritReserved EnergyShield Ward Armour Evasion EvadeChance
    BlockChance SpellBlockChance MovementSpeedMod TotalEHP PhysicalMaximumHitTaken
    FireMaximumHitTaken ColdMaximumHitTaken LightningMaximumHitTaken ChaosMaximumHitTaken
    Str Dex Int ReqStr ReqDex ReqInt FireResist ColdResist LightningResist ChaosResist
    FireResistTotal ColdResistTotal LightningResistTotal ChaosResistTotal
    HitChance AccuracyHitChance CritChance CritMultiplier Speed ProjectileCount AverageDamage
    FreezeBuildupAvg ProjectileSpeedMod AreaOfEffectRadiusMetres
    AverageHit TotalDPS CombinedDPS TotalDot FullDPS
]]
local function numbers(output, all)
    local stats = {}
    local function put(k,v)
        if type(v) == "number" and v == v and math.abs(v) ~= math.huge then stats[k] = v end
    end
    if all then
        for k, v in pairs(output) do if type(k) == "string" then put(k,v) end end
    else
        for key in summaryStats:gmatch("%S+") do put(key,output[key]) end
    end
    return stats
end

-- Use exactly the names, stat sets and requirements exposed by this build.
-- A triggered subskill can share its socket group with the parent skill.
local function skillOptions()
    local options, required = array(), 0
    for index, group in ipairs(build.skillsTab.socketGroupList) do
        if group.enabled then
            for _, gem in ipairs(group.gemList) do
                if gem.enabled and gem.reqLevel then required = math.max(required, gem.reqLevel) end
            end
            for _, active in ipairs(group.displaySkillList or {}) do
                local effect = active.activeEffect.grantedEffect
                local parts = array()
                for _, part in ipairs(effect.statSets or {}) do
                    if part.label then table.insert(parts, part.label) end
                end
                table.insert(options, {name=effect.name, group=index, parts=parts})
            end
        end
    end
    return options, required
end

local function simulate(request, source, change)
    phase = "import"
    wipeGlobalCache()
    if source.xml then
        loadBuildFromXML(source.xml, "Simulation")
    else
        loadBuildFromJSON(json.encode(source.ggg))
    end
    healthy()
    local raw = source.ggg
    if raw then
        resolveQuestChoices(raw.passives)
        check(raw.level == build.characterLevel, "POB_LEVEL_MISMATCH")
        local t = build.spec.tree
        check(t.classNameMap[raw.class] or t.ascendNameMap[raw.class] or
              t.internalAscendNameMap[raw.class], "POB_CLASS_UNKNOWN")
        for i, entry in ipairs(raw.skills) do
            local group = build.skillsTab.socketGroupList[i]
            check(group and #group.gemList == 1 + #(entry.socketedItems or {}),
                  "POB_GEM_NOT_IMPORTED", tostring(i))
        end
    end
    phase = "equipment"
    equip(change.items)
    phase = "config"
    configure(request.config)
    phase = "skill"
    choose(request.skill)
    if change.support then replaceSupport(change.support, raw) end
    healthy()
    local env = build.calcsTab.mainEnv
    local mainSkill = env.player.mainSkill
    local effect = mainSkill.activeEffect
    local info = {
        name=effect.grantedEffect.name, level=effect.level, group=build.mainSocketGroup,
        disabled=not not effect.statSet.skillFlags.disable, disableReason=mainSkill.disableReason,
        part=effect.statSet.statSet.label, partIndex=effect.statSet.index, supports=array(),
    }
    if request.skill then
        check(info.name == request.skill.name, "POB_SKILL_NOT_APPLIED")
        check(not request.skill.part or info.part == request.skill.part, "POB_PART_NOT_APPLIED")
        check(not request.skill.weaponSet or env.weaponSet == request.skill.weaponSet,
              "POB_WEAPON_SET_NOT_APPLIED")
    end
    for _, link in ipairs(mainSkill.effectList) do
        if link.grantedEffect.support then table.insert(info.supports, link.grantedEffect.name) end
    end
    local tab = build.itemsTab
    -- ImportItem skips requirements when socketed children are present.
    -- Keep the GGG requirement alongside the engine's own result.
    local levels = {}
    for _, list in ipairs({raw and raw.equipment or {}, change.items or {}}) do
        for _, source in ipairs(list) do
            for _, req in ipairs(source.requirements or {}) do
                if req.name == "Level" and req.values[1] then
                    levels[source.id] = tonumber(req.values[1][1])
                end
            end
        end
    end
    local equipment = {}
    for k, cell in pairs(tab.slots) do
        local item = tab.items[cell.selItemId]
        if item then
            local weapon = item.weaponData and item.weaponData[1]
            local key = cell.weaponSet and baseWeaponSlotName(k) or k
            local active = (not cell.weaponSet or cell.weaponSet == env.weaponSet)
                           and env.player.itemList[key] ~= nil
            if item.type == "Flask" then active = env.flasks[item] == true end
            if item.type == "Charm" then active = env.charms[item] == true end
            local grants = array()
            for _, grant in ipairs(item.grantedSkills or {}) do
                table.insert(grants, {skillId=grant.skillId, level=grant.level})
            end
            equipment[k] = {grantedSkills=grants, runes=item.runes or array(),
                            itemSocketCount=item.itemSocketCount, gggRequiredLevel=levels[item.uniqueID],
                            base=item.baseName, name=item.title, active=active,
                            weaponDps=weapon and weapon.TotalDPS,
                            requiredLevel=tonumber(item.requirements and item.requirements.level)}
        end
    end
    for _, item in ipairs(change.items or {}) do
        local key = slots[item.inventoryId]
        check(equipment[key] and equipment[key].active, "POB_INACTIVE_SLOT", key)
    end
    local input, config = build.configTab.input, {}
    for k in pairs(request.config) do config[k] = input[k] end
    for _, k in ipairs({"enemyIsBoss","enemyDistance","enemyLevel","resistancePenalty"}) do
        config[k] = input[k]
    end
    phase = "output"
    local result = {
        stats=numbers(build.calcsTab.mainOutput, request.allStats),
        skill=info, equipment=equipment, level=build.characterLevel, class=build.spec.curClassName,
        ascendancy=build.spec.curAscendClassName, tree=build.spec.treeVersion,
        coverage=coverage(raw, change.items),
        weaponSet=env.weaponSet, config=config, enemyLevel=env.enemyLevel,
    }
    result.skillOptions, result.requiredGemLevel = skillOptions()
    if request.exportBuild then result.xml = check(build:SaveDB("code"), "POB_EXPORT_FAILED") end
    return result
end

local function run()
    dofile("HeadlessWrapper.lua")
    check(loadBuildFromJSON and loadBuildFromXML and build, "POB_STARTUP_FAILED")
    local req = check(json.decode(message), "POB_INPUT_INVALID")
    local out = {baseline=simulate(req, req.source, {}), variants=array()}
    for i, change in ipairs(req.changes) do
        caseIndex = i
        table.insert(out.variants, simulate(req, change.source or req.source, change))
    end
    return json.encode(out)
end

local ok, result = xpcall(run, function(err)
    -- A source file and line number are sufficient to debug a bad import.
    -- Never forward the message, which may contain private item or XML data.
    local loc = tostring(err):match("^([%w_/.%-]+%.lua:%d+):")
    return loc and loc:match("([^/]+%.lua:%d+)$")
end)
if ok then
    write(result, "\n")
else
    write(json.encode({error=failure or {code="POB_ENGINE_ERROR",phase=phase,caseIndex=caseIndex,location=result}}), "\n")
    os.exit(1)
end
