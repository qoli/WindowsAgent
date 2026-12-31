# Fixed memory paths. Only surface probes enforce ancestor visibility.
SIDE_PATH = [22,2,0,0,0,0,1,11,0,0,0]
PATH = [37, 2, 0, 0, 0, 1, 1, 0, 0, 0]
STATE_REF = "48 39 2D ?? ?? ?? ?? 0F 85 ?? ?? ?? ?? B9 ?? ?? ?? ?? E8 ?? ?? ?? ?? 48 8B F8 48 89 44 24 50"

def require(ok, code):
    if not ok:
        job.fail(code="PAGE_" + code, message="Unverified personal stash observation")

def ptr(n, code="POINTER"):
    require(n >= 65536 and n < 0x7ffffffff000 and n % 8 == 0, code)
    return n

def batch(fields):
    values = []
    for i in range(0, len(fields), 512):
        reads = []
        for address, kind in fields[i:i+512]:
            req = dict(address="0x%x" % address, type=kind if type(kind) == "string" else "bytes")
            if req["type"] == "bytes":
                req["length"] = kind
            reads.append(req)
        rows = observer.memory.read_batch(reads=reads)["reads"]
        require(len(rows) == len(reads), "SHORT_BATCH")
        for j, row in enumerate(rows):
            req = reads[j]
            require(row["type"] == req["type"] and int(row["address"], 0) == int(req["address"], 0) and
                    row["bytesRead"] == req.get("length", 8 if req["type"] == "pointer" else 1 if req["type"] == "u8" else 2 if req["type"] == "u16" else 4), "READ")
            values.append(row["value"])
    return values

def pointer(address):
    return ptr(batch([(address, "pointer")])[0])

def state_slot(module):
    base = ptr(int(module["baseAddress"], 0))
    size = module["size"]
    require(size >= 4096 and base+size < 0x800000000000, "IMAGE")
    mz, off = batch([(base, "u16"), (base+60, "u32")])
    require(mz == 0x5a4d and off >= 64 and off+24 < size, "DOS")
    pe = base+off
    magic, arch, n, opt = batch([(pe, "u32"), (pe+4, "u16"), (pe+6, "u16"), (pe+20, "u16")])
    require(magic == 0x4550 and arch == 0x8664 and n > 0 and n <= 96 and off+24+opt+40*n <= size, "PE")
    headers = [pe+24+opt+40*i for i in range(n)]
    names = batch([(h, 8) for h in headers])
    code = [h for i,h in enumerate(headers) if names[i] == "2E74657874000000"]
    require(len(code) == 1, "CODE")
    h = code[0]
    length, rva, flags = batch([(h+8, "u32"), (h+12, "u32"), (h+36, "u32")])
    require(flags & 0x20000000 and rva >= 4096 and length >= 31 and length <= 300*1024*1024 and rva+length <= size, "SECTION")
    hits = observer.memory.scan(pattern=STATE_REF, regions=[dict(base_address="0x%x" % (base+rva), size=length)], max_matches=2)["matches"]
    if not hits:
        return None
    require(len(hits) == 1, "AMBIGUOUS")
    at = int(hits[0]["address"], 0)
    require(at >= base+rva and at+31 <= base+rva+length, "MATCH")
    rip = observer.memory.resolve_rip(address=hits[0]["address"], displacement_offset=3, instruction_length=7)
    slot = ptr(int(rip["targetAddress"], 0))
    require(slot >= base and slot+8 <= base+size, "STATE_SLOT")
    return slot

def container(slot, path, probe=False, optional=False):
    game = pointer(slot)
    active = pointer(game+16)
    state = pointer(active)
    node = pointer(state+0x308)
    chain = [game, active, state]
    for depth, index in enumerate(path + [None]):
        require(node not in chain, "CYCLE")
        own = batch([(node+8, "pointer")])[0]
        if probe:
            flags = batch([(node+360,"u32")])[0]
        require(own == node, "SELF_D%d" % depth)
        if probe and (not (flags & 2048) or index == None):
            # Do not even read child bounds under a hidden panel.
            return chain+[node], bool(flags & 2048)
        first, end = batch([(node+16, "pointer"), (node+24, "pointer")])
        chain.extend([node, first, end])
        if index == None and first == 0 and end == 0:
            return chain, []
        if optional and first == 0 and end == 0:
            return chain,None
        if probe == "BAG" and first == 0 and end == 0:
            return chain,False
        code="POINTER_VECTOR_%d_D%d"%(path[0],depth)
        count = (ptr(end,code)-ptr(first,code))//8
        require(count >= 0 and count <= (576 if index == None else 1024), "VECTOR")
        if index == None:
            nodes = batch([(first+i*8, "pointer") for i in range(count)])
            require(len({ptr(x,"POINTER_NODE_%d"%path[0]): True for x in nodes}) == count, "DUPLICATE")
            return chain, nodes
        if optional and index>=count:
            return chain,None
        if path in [PATH,PATH[:8]] and depth == 7:
            # The parent keeps a child per opened page. Read visibility only,
            # never child vectors or items of an inactive page.
            require(count >= 1 and count <= 24, "PAGE_WINDOWS")
            pages = batch([(first+i*8,"pointer") for i in range(count)])
            flags = batch([(ptr(page,"POINTER_PAGE")+360,"u32") for page in pages])
            active_pages = [p for p,v in zip(pages,flags) if v & 2048]
            if probe and not active_pages:
                return chain,False
            if not probe and count==1 and path==PATH[:8]:
                active_pages=pages
            if optional and path == PATH[:8] and not active_pages:
                return chain,None
            if not probe and count == 1 and path == PATH:
                active_pages = pages
            require(len(active_pages) == 1, "VISIBLE_WINDOWS_%d_OF_%d" % (len(active_pages),count))
            node = active_pages[0]
            continue
        if probe=="BAG" and index>=count:
            return chain,False
        require(index < count, "PATH_INDEX_D%d" % depth)
        child = batch([(first+index*8,"pointer")])[0]
        if optional and not child:
            return chain,None
        node = ptr(child,"POINTER_CHILD_%d_D%d"%(path[0],depth))

BAG_PATH = [36,5,39]
SIDE_BAG_PATH = [22,2,1,0,0,0,0,2]

def visible_bag(slot):
    paths=[BAG_PATH,SIDE_BAG_PATH]
    evidence=[container(slot,path,"BAG") for path in paths]
    selected=[i for i,(_,shown) in enumerate(evidence) if shown]
    require(len(selected)<=1,"BAG_AMBIGUOUS")
    if not selected:
        return None,evidence
    i=selected[0]
    if paths[i]==SIDE_BAG_PATH:
        chain=evidence[i][0]
        # The side panel contains separate equipment and inventory groups.
        frames=special_boxes([chain[-4],chain[-1]]).values()
        require(frames==[[10,10,953,409],[10,10,933,389]],"BAG_FRAME")
    return paths[i],evidence

def item_container(slot, path):
    if path not in [PATH, PATH[:8], BAG_PATH]:
        chain,nodes=container(slot,path)
        return path,chain,nodes
    side = SIDE_BAG_PATH if path==BAG_PATH else SIDE_PATH[:9] if path==PATH[:8] else SIDE_PATH
    records = [container(slot,p,optional=True) for p in [path,side]]
    candidates = [i for i,(_,nodes) in enumerate(records) if nodes!=None]
    if len(candidates)==2:
        # Compare layout roots only when both have a complete path.
        hints=batch([(records[i][0][6]+360,"u32") for i in candidates])
        marked=[i for i,f in enumerate(hints) if f&2048]
        if len(marked)==1:
            candidates=marked
        else:
            populated=[i for i in candidates if records[i][1]]
            if len(populated)==1:
                candidates=populated
    require(len(candidates)<=1,"BAG_AMBIGUOUS" if path==BAG_PATH else "STASH_AMBIGUOUS")
    if not candidates:
        return None,records,[]
    i=candidates[0]
    chain,nodes=records[i]
    if i and path==BAG_PATH:
        frames=special_boxes([chain[-6],chain[-3]]).values()
        require(frames==[[10,10,953,409],[10,10,933,389]],"BAG_FRAME")
    return side if i else path,records,nodes

def observe(slot, path, inspect_focus):
    selected, chain, nodes = item_container(slot, path)
    own = batch([(p+8,"pointer") for p in nodes])
    require(own == nodes, "SELF")
    fields = [(256,"f32"),(260,"f32"),(624,"f32"),(628,"f32"),(1248,"pointer")]
    raw = batch([(p+off, kind) for p in nodes for off,kind in fields])
    rows=[raw[i:i+5] for i in range(0,len(raw),5)]
    # Empty and selection placeholders are grid children too. Retain them
    # in the consistency fence, never treat them as inventory entities.
    focus=None
    if inspect_focus and nodes:
        grid=chain[1 if selected in [SIDE_PATH,SIDE_BAG_PATH] else 0][0][-3]
        focus=batch([(grid+832,"pointer")])[0]
    return chain, selected, nodes, rows, focus

def units(value, unit, axis, index):
    scaled = value/unit
    n = int(scaled+0.5)
    if n < 0 or n > 24 or abs(scaled-n) >= 0.125:
        job.fail(code="PAGE_GEOMETRY",message="Visible slot index=%d axis=%s cellHundredths=%d" % (index,axis,int(max(-10000,min(10000,scaled*100)))))
    return n

def metadata(entities):
    details = batch([(e+8,"pointer") for e in entities])
    headers = batch([(ptr(d,"POINTER_DETAILS")+off,"pointer") for d in details for off in [8,24]])
    fields = []
    for i in range(0,len(headers),2):
        p,n = headers[i:i+2]
        require(n >= 16 and n <= 200, "KEY_LENGTH")
        fields.append((ptr(p,"POINTER_KEY"),2*n))
    keys = []
    for i, data in enumerate(batch(fields)):
        require(len(data) == fields[i][1]*2, "KEY_SIZE")
        chars = []
        for j in range(0,len(data),4):
            c = int(data[j:j+2],16)
            require(data[j+2:j+4] == "00" and c >= 32 and c <= 126, "KEY_CHAR")
            chars.append(chr(c))
        key = "".join(chars)
        require(key.startswith("Metadata/Items/") and ".." not in key and "\\" not in key, "KEY")
        keys.append(key[15:])
    return keys

# Caller owns visibility, key/geometry binding and the post-read consistency fence.
# All operations use the enclosing finite observation's batch, ptr and require.
# Table rows are packed records, not aligned UI objects. Validate their range
# independently. No alignment assumptions about UTF-16 data inside a record.
def item_address(value, field, align=1):
    require(value >= 65536 and value < 0x7ffffffff000 and value % align == 0, "ITEM_" + field)
    return value

def item_vectors(headers, stride, maximum):
    fields = [(h + off, "pointer") for h in headers for off in [0, 8, 16]]
    data = batch(fields) if fields else []
    vectors = []
    for i in range(0, len(data), 3):
        start, end, limit = data[i:i+3]
        if start == 0 and end == 0 and limit == 0:
            vectors.append([])
            continue
        require(start >= 65536 and start % min(stride, 8) == 0 and start <= end and
                end <= limit and limit < 0x800000000000 and (end-start) % stride == 0 and
                (limit-start) % stride == 0 and end-start <= maximum*stride, "ITEM_VECTOR")
        vectors.append([start + j*stride for j in range((end-start)//stride)])
    return vectors

def item_component_names(addresses):
    # Read only enough of a component key to distinguish the reviewed exact names.
    allowed = ["Mods","Stack","Base","Quality","Sockets"]
    pending = addresses
    prefixes = {p: "" for p in addresses}
    names = {}
    for i in range(8):
        if not pending:
            break
        next_keys = []
        chars = batch([(p+i, "u8") for p in pending])
        for p, ch in zip(pending, chars):
            if ch == 0:
                if prefixes[p] in allowed:
                    names[p] = prefixes[p]
            elif 32 <= ch and ch <= 126:
                prefixes[p] += chr(ch)
                if any([k.startswith(prefixes[p]) for k in allowed]):
                    next_keys.append(p)
        pending = next_keys
    return names

def item_components(entities):
    details = batch([(e+8, "pointer") for e in entities])
    tables = batch([(ptr(d)+40, "pointer") for d in details])
    lists = item_vectors([e+16 for e in entities], 8, 256)
    unique = {item_address(t,"DIRECTORY",8): True for t in tables}.keys()
    indexes = item_vectors([t+40 for t in unique], 16, 256)
    slots = [p for group in indexes for p in group]
    raw = batch([(p+off, kind) for p in slots for off, kind in [(0, "pointer"), (8, "u32")]]) if slots else []
    strings = {}
    for i in range(0, len(raw), 2):
        require(raw[i] >= 65536 and raw[i] < 0x7ffffffff000, "ITEM_COMPONENT_NAME")
        strings[raw[i]] = True
    names = item_component_names(strings.keys())
    lookup = {}
    cursor = 0
    for table, group in zip(unique, indexes):
        wanted = {}
        for _ in group:
            name = names.get(raw[cursor])
            index = raw[cursor+1]
            cursor += 2
            if name:
                require(name not in wanted and index not in wanted.values(), "ITEM_COMPONENT_DUPLICATE")
                wanted[name] = index
        lookup[table] = wanted
    targets = []
    for i, table in enumerate(tables):
        for name, index in lookup[table].items():
            require(index < len(lists[i]), "ITEM_COMPONENT_INDEX")
            targets.append((i, name, lists[i][index]))
    pointers = batch([(slot, "pointer") for _, _, slot in targets]) if targets else []
    found = {k:{} for k in ["Mods","Stack","Base","Quality","Sockets"]}
    seen = {}
    for (i, name, _), value in zip(targets, pointers):
        require(item_address(value,"COMPONENT",8) not in seen, "ITEM_COMPONENT_ALIAS")
        seen[value] = True
        found[name][i] = value
    return found

def item_mod_ids(records):
    # Stop each bounded UTF-16 lookup at its first NUL. IDs are opaque, not tiers.
    unique = {item_address(r,"MOD_ROW"): True for r in records if r}.keys()
    if not unique:
        return {}
    starts = batch([(r, "pointer") for r in unique])
    active = {}
    for record, address in zip(unique, starts):
        if address:
            require(address >= 65536 and address < 0x7ffffffff000, "ITEM_MOD_ID")
            active[record] = address
    ids = {}
    text = {r: [] for r in active}
    for j in range(80):
        if not active:
            break
        chars = batch([(a+2*j, "u16") for a in active.values()])
        remaining = {}
        for r, ch in zip(active.keys(), chars):
            if ch == 0:
                if text[r]:
                    ids[r] = "".join(text[r])
            elif ch >= 33 and ch <= 126:
                text[r].append(chr(ch))
                remaining[r] = active[r]
        active = remaining
    return ids

def item_affixes(known, output):
    groups = [("implicit", 160), ("explicit", 184), ("enchant", 208)]
    requests = [(i, group, p+off) for i, p in known.items() for group, off in groups]
    vectors = item_vectors([a for _, _, a in requests], 64, 32)
    rows = []
    for (i, group, _), entries in zip(requests, vectors):
        for entry in entries:
            rows.append((i, group, entry))
    if not rows:
        return
    records = batch([(p+40, "pointer") for _, _, p in rows])
    ids = item_mod_ids(records)
    # A nameless record invalidates that item's list. Never read its rolls.
    missing = {i: True for (i, _, _), r in zip(rows, records) if r not in ids}
    usable = [(i, group, p, ids[r]) for (i, group, p), r in zip(rows, records) if i not in missing]
    vectors = item_vectors([p for _, _, p, _ in usable], 4, 8)
    fields = [(a, "i32") for cells in vectors for a in cells]
    values = batch(fields) if fields else []
    cursor = 0
    for (i, group, _, name), cells in zip(usable, vectors):
        end = cursor + len(cells)
        if "affixes" not in output[i]:
            output[i]["affixes"] = []
        output[i]["affixes"].append(dict(group=group, id=name, rolls=values[cursor:end]))
        cursor = end

def item_base_names(bases, output):
    # Display base only. A rare or unique's individual name is independent.
    rows = batch([(p+16, "pointer") for p in bases.values()])
    addresses = {i: item_address(r,"BASE_ROW")+48 for i,r in zip(bases.keys(),rows) if r}
    for i,v in item_text(addresses).items():
        output[i]["baseName"]=v

def item_text(addresses, multiline=False):
    result={}
    if not addresses:
        return result
    bounds = batch([(p+off,"pointer") for p in addresses.values() for off in [16,24]])
    names, heap = {}, []
    for j,i in enumerate(addresses.keys()):
        n, cap = bounds[2*j:2*j+2]
        if not n or n > 96 or cap < n or cap > 4096:
            continue
        if cap < 8:
            names[i] = (addresses[i],n)
        else:
            heap.append((i,n))
    if heap:
        data = batch([(addresses[i],"pointer") for i,_ in heap])
        for (i,n),p in zip(heap,data):
            if p:
                names[i] = (item_address(p,"BASE_TEXT"),n)
    if names:
        fields = [(p,(n+1)*2) for p,n in names.values()]
        for i,s in zip(names.keys(),batch(fields)):
            text = []
            if not s.endswith("0000"):
                continue
            for j in range(0,len(s)-4,4):
                c = int(s[j:j+2],16) + 256*int(s[j+2:j+4],16)
                if multiline and c in [10,13]:
                    text.append(chr(c))
                    continue
                if c < 32 or (c >= 0xd800 and c <= 0xdfff) or c >= 0xfffd:
                    break
                text.append(chr(c))
            if len(text) == names[i][1] and "".join(text).strip():
                result[i] = "".join(text)
    return result

def item_title_words(known,output):
    # Only the exact foreign key into the localized Words table is meaningful.
    sources={i:p for i,p in known.items() if output[i].get("rarity") in ["UNIQUE","RARE"]}
    if not sources:
        return
    bounds=batch([(p+off,"pointer") for p in sources.values() for off in [24,32]])
    entries=[]
    for j,i in enumerate(sources.keys()):
        a,b=bounds[2*j:2*j+2]
        if a and b-a==(16 if output[i]["rarity"]=="UNIQUE" else 32):
            entries.extend([(i,item_address(a+16*k,"NAME_KEY",8)) for k in range((b-a)//16)])
    if not entries:
        return
    raw=batch([(k+o,"pointer") for _,k in entries for o in [0,8]])
    records=[(i,raw[j*2],raw[j*2+1]) for j,(i,_) in enumerate(entries)]
    tables={item_address(t,"WORDS_TABLE",8)+8:True for _,_,t in records if t}
    names=item_text({a-8:a for a in tables})
    keys=[(i,item_address(row,"WORD")+48) for i,row,t in records if row and names.get(t,"").lower()=="data/balance/words.dat"]
    words=batch([(a,"pointer") for _,a in keys])
    active={i:item_address(p,"WORD_TEXT",2) for i,p in enumerate(words) if p}
    texts=[[] for _ in words]
    done={}
    for j in range(49):
        if not active:
            break
        codes=batch([(p+2*j,"u16") for p in active.values()])
        nxt={}
        for i,c in zip(active.keys(),codes):
            if c==0 and texts[i]:
                done[i]="".join(texts[i])
            elif c>=32 and c<0xd800 and c not in [60,62,123,125,91,93]:
                texts[i].append(chr(c))
                nxt[i]=active[i]
        active=nxt
    titles={}
    for j,(i,_) in enumerate(keys):
        if j in done:
            if i not in titles:
                titles[i]=[]
            titles[i].append(done[j].strip())
    for i,parts in titles.items():
        if len(parts)==(1 if output[i]["rarity"]=="UNIQUE" else 2):
            output[i]["name"]=" ".join(parts)

def item_label(row,key,has_mods):
    base=row.get("baseName","")
    if not base:
        return
    # Unmodified stackables and gems expose their label directly on Base.
    # Never substitute a base for an unknown rolled equipment title.
    if row.get("rarity")=="NORMAL" or (not has_mods and ("stackCount" in row or key.split("/")[0] in ["Gem","Gems"])):
        row["name"]=base
    if base.startswith("未切割") and "寶石（等級 " in base and base.endswith("）"):
        label=base.split("寶石（等級 ")[-1][:-len("）")]
        if label.isdigit() and len(label)<=2 and int(label)>0 and int(label)<=40:
            row["skillLevel"]=int(label)

# doubleCorrupted: GGG reported both corrupted and doubleCorrupted for an
# Ice Shot (冰霜射擊) gem whose tooltip read "雙重 Corrupted". The skills panel
# did not expose a verified slot-to-item binding through this reader.
# Bind the visible gem first, then compare single and double corruption
# against GGG records on the same build. Level bonuses do not count corruptions.
def item_corruption_flags(bases):
    # Base.isCorrupted is bit zero. The other bits and Mods identification
    # word are independent. Only read Base components of visible owners.
    return [bool(v & 1) for v in batch([(p+199,"u8") for p in bases.values()])]

def item_extra(components, output):
    if components["Base"]:
        item_base_names(components["Base"], output)
    quality = components["Quality"]
    if quality:
        for i,q in zip(quality.keys(),batch([(p+24,"i32") for p in quality.values()])):
            if q >= 0 and q <= 30:
                output[i]["quality"] = q
    sockets = components["Sockets"]
    if sockets:
        # Count only the bytes in the kinds vector. Never follow socket contents.
        for i,v in zip(sockets.keys(),item_vectors([p+96 for p in sockets.values()],1,6)):
            if v:
                output[i]["sockets"] = len(v)

def item_fields(entities, keys):
    require(len(entities) == len(keys) and len(entities) <= 576, "ITEM_COUNT")
    if not entities:
        return []
    require(len({ptr(e): True for e in entities}) == len(entities), "ITEM_DUPLICATE")
    require(all([type(k) == "string" and len(k) > 0 and len(k) <= 185 for k in keys]), "ITEM_KEY")
    result = [dict(identification="UNKNOWN") for _ in keys]
    components = item_components(entities)
    bases = components["Base"]
    flags = item_corruption_flags(bases)
    item_extra(components, result)
    stacks = components["Stack"]
    if stacks:
        counts = batch([(p+24, "u32") for p in stacks.values()])
        for i, count in zip(stacks.keys(), counts):
            if count > 0 and count <= 2147483647:
                result[i]["stackCount"] = count
    mods = components["Mods"]
    if mods:
        known = {}
        rarities = ["NORMAL", "MAGIC", "RARE", "UNIQUE"]
        data = batch([(p+off, "u32") for p in mods.values() for off in [144, 148, 576]])
        for j, i in enumerate(mods.keys()):
            flag, rarity, level = data[3*j:3*j+3]
            if rarity < len(rarities):
                result[i]["rarity"] = rarities[rarity]
            if level >= 1 and level <= 100:
                result[i]["itemLevel"] = level
            if flag == 0:
                result[i]["identification"] = "UNIDENTIFIED"
            elif flag == 1:
                result[i]["identification"] = "IDENTIFIED"
                known[i] = mods[i]
        if known:
            item_title_words(known,result)
            item_affixes(known, result)
            require(batch([(p+144, "u32") for p in known.values()]) == [1 for _ in known], "ITEM_IDENTIFICATION_CHANGED")
    require(item_corruption_flags(bases)==flags,"ITEM_CORRUPTION_CHANGED")
    for i,flag in zip(bases.keys(),flags):
        result[i]["corrupted"]=flag
    for i,(row,key) in enumerate(zip(result,keys)):
        item_label(row,key,i in mods)
        missing = [k for k in ["baseName","quality","sockets","rarity", "itemLevel", "stackCount", "affixes"] if k not in row]
        if row["identification"] == "UNKNOWN":
            missing.append("identification")
        row["missing"] = missing + [k for k in ["name","corrupted","skillLevel","price"] if k not in row]
    return result

# Only follow the active special page. Siblings supply visibility bits only.
def item_tip_lines(labels):
    lines=[]
    for label in labels:
        for raw in label.split("\n"):
            v=raw.strip()
            if v in ["[Corrupted|已汙染]","[Corrupted|已腐化]"]:
                v=v[11:-1]
            if v:
                lines.append(v)
    return lines

def item_corruption(row,lines):
    # Only standalone status labels on the current owner's visible tooltip.
    # A corrupted-colour mod, fractured item or missing label proves nothing.
    if not any([v in ["已汙染","已腐化","Corrupted","<corrupted>{已汙染}","<corrupted>{已腐化}","<corrupted>{Corrupted}"] for v in lines]):
        return
    require(row.get("corrupted",True)==True,"ITEM_CORRUPTION_CHANGED")
    row["corrupted"]=True
    row["missing"]=[k for k in row["missing"] if k!="corrupted"]

def item_tip_evidence(lines,base):
    if not base or len([v for v in lines if v==base])!=1 or any(["未鑑定" in v for v in lines]):
        return False
    # Never infer identification from the absence of a warning or corruption.
    stats={v:True for v in lines if len(v)>2 and v[0] in "+-" and v[1].isdigit()}
    return len(stats)>=2

def special_children(nodes, visible_only=True):
    spans = batch([(p+off,"pointer") for p in nodes for off in [16,24]])
    reads, owners = [], []
    result = {p:[] for p in nodes}
    for i,p in enumerate(nodes):
        a,b = spans[i*2:i*2+2]
        if not a and not b:
            continue
        require(0 <= ptr(b)-ptr(a) and b-a <= 4608, "SPECIAL_VECTOR")
        for j in range((b-a)//8):
            reads.append((a+j*8,"pointer"))
            owners.append((p,j))
    require(len(reads)<=1200,"SPECIAL_LIMIT")
    children = batch(reads)
    if not visible_only:
        for (p,j),c in zip(owners,children):
            result[p].append((j,ptr(c)))
        return result
    flags = batch([(ptr(c)+360,"u32") for c in children])
    for (p,j),c,f in zip(owners,children,flags):
        if f & 2048:
            result[p].append((j,c))
    return result

def special_boxes(nodes):
    data = batch([(p+off,k) for p in nodes for off,k in [(8,"pointer"),(256,"f32"),(260,"f32"),(624,"f32"),(628,"f32")]])
    out = {}
    for i,p in enumerate(nodes):
        own,x,y,w,h=data[5*i:5*i+5]
        require(own==p and p not in out,"SPECIAL_SELF")
        out[p]=[int(v+0.5) if v>=0 else int(v-0.5) for v in [x,y,w,h]]
    return out

def special_one(children,index=None,stage="NODE"):
    found=[(j,p) for j,p in children if index==None or j==index]
    if len(found)!=1:
        job.fail(code="PAGE_SPECIAL_SELECTION",message="stage=%s index=%s visible=%d matches=%d" % (stage,index,len(children),len(found)))
    return found[0]

def special_walk(node,indexes,stage="PATH"):
    for i in indexes:
        _,node=special_one(special_children([node])[node],i,stage)
    return node

def special_fixed(root,kind):
    # Inactive siblings can have the same bounds. Never descend into them.
    if kind=="FRAGMENTS":
        nodes=[special_walk(root,[0,0])]
    else:
        nodes=[p for _,p in special_children([root])[root]]
    boxes=special_boxes(nodes)
    panels=[p for p in nodes if boxes[p][2:]==[936,936]]
    if len(panels)!=1:
        job.fail(code="PAGE_FIXED_PANEL",message="%s visibleChildren=%d matchingPanels=%d" % (kind,len(nodes),len(panels)))
    panel=panels[0]
    tiles=[p for _,p in special_children([panel])[panel]]
    if kind=="CURRENCY":
        tiles.extend([p for p in nodes if boxes[p][2:] in [[78,78],[120,240]]])
    geometry=special_boxes(tiles)
    slots={}
    for t in tiles:
        x,y,w,h=geometry[t]
        if [w,h] in [[78,78],[120,240],[156,156],[156,78],[78,156]]:
            loc=(y+h//2,x+w//2)
            require(loc not in slots and x>=0 and y>=0 and x+w<=938 and y+h<=938,"FIXED_POSITION")
            slots[loc]=t
    if kind=="FRAGMENTS" and len(slots)!=20:
        job.fail(code="PAGE_SLOT_LAYOUT",message="Fragment slot sizes %s" % [b[2:] for b in geometry.values()][:24])
    require(len(slots)>0,"FIXED_MISSING")
    content=special_children(slots.values())
    coords=[]
    row,col,last=0,0,-1
    for loc in sorted(slots):
        if loc[0]!=last:
            row,col,last=row+1,0,loc[0]
        col+=1
        children=content[slots[loc]]
        if children:
            _,node=special_one(children,0)
            coords.append((row,col,node))
    return coords,dict(slotCount=len(slots)),panel

def special_counters(bar):
    icons=special_children([bar])[bar]
    require(len(icons) in [2,9],"SPECIAL_BAR")
    labels=[special_one(v,1)[1] for v in special_children([p for _,p in icons]).values()]
    return decimal_labels(labels)

def decimal_labels(labels):
    words=batch([(p+856+off,k) for p in labels for off,k in [(16,"pointer"),(0,"u16"),(2,"u16"),(4,"u16")]])
    counts=[]
    for j in range(0,len(words),4):
        n=words[j]
        digits=words[j+1:j+1+min(3,n)]
        if n<1 or n>3 or any([v<48 or v>57 for v in digits]):
            counts.append(None)
        else:
            counts.append(int("".join([chr(v) for v in digits])))
    return counts

# Scope is the current stash page, never the other cached stash windows.
# Descendant visibility describes rendering, not membership of a collection.
def mounted_path(nodes,path):
    for index in path:
        children=special_children(nodes.values(),False)
        nodes={k:c for k,p in nodes.items() for j,c in children[p] if j==index}
    return nodes

def mounted_selection(nodes):
    flags=batch([(p+360,"u32") for p in nodes.values()])
    marked=[k for k,f in zip(nodes.keys(),flags) if f&2048]
    return marked[0] if len(marked)==1 else 0

def mounted_view(slot,kind):
    _,chain,nodes=item_container(slot,PATH[:8])
    require(nodes,"SPECIAL_ROOT")
    root=nodes[0]
    gem=kind=="GEMS_VISIBLE"
    parent=mounted_path({0:root},[1,0,1] if gem else [1]).get(0)
    require(parent,"MOUNTED_PARENT")
    groups={i+1:c for i,c in special_children([parent],False)[parent]}
    require(len(groups)<=(64 if gem else 16),"MOUNTED_GROUPS")
    coords=[]
    info={}
    if gem:
        grids=mounted_path(groups,[1])
        headers=mounted_path(groups,[0,0])
        captions=item_text({k:p+856 for k,p in headers.items()})
        levels={}
        for k,caption in captions.items():
            text=caption.strip().replace(" ","")
            num=text[len("等級"):]
            if text.startswith("等級") and num.isdigit() and len(num)<=2 and int(num) in range(1,41):
                levels[k]=int(num)
        # Derive positions from collection-local slots, independent of viewport.
        children=special_children(grids.values(),False)
        cells=[c for g in grids.values() for _,c in children[g]]
        require(len(cells)<=500,"MOUNTED_COUNT")
        owners=mounted_path({p:p for p in cells},[0])
        require(len(owners)==len(cells),"MOUNTED_OWNER")
        boxes=special_boxes(cells)
        base=0
        ordered=sorted([(b[1],p) for p,b in special_boxes([groups[k] for k in grids]).items()])
        by_node={groups[k]:k for k in grids}
        for _,node in ordered:
            k=by_node[node]
            slots=[]
            for _,c in children[grids[k]]:
                x,y=boxes[c][:2]
                require(x>=0 and y>=0 and x<852 and not x%71 and not y%71,"GEM_CELL")
                slots.append((y//71*12+x//71,owners[c]))
            for i,(pos,o) in enumerate(sorted(slots)):
                require(pos==i,"MOUNTED_GAP")
                coords.append((base+1+i//12,1+i%12,o,levels.get(k,0),0))
            base+=(len(slots)+11)//12
        require(base<=64,"GEM_RANGE")
        info.update(visibleRows=base)
    else:
        decks=mounted_path(groups,[0,1])
        children=special_children(decks.values(),False)
        pages={(k,j+1):c for k,p in decks.items() for j,c in children[p]}
        require(all([j<=6 for k,j in pages]),"MOUNTED_PAGES")
        grids=mounted_path(pages,[0])
        cells=special_children(grids.values(),False)
        tiles=[c for g in grids.values() for _,c in cells[g]]
        require(len(tiles)<=576,"MOUNTED_COUNT")
        boxes=special_boxes(tiles)
        for (k,j),grid in grids.items():
            for _,c in cells[grid]:
                x,y=boxes[c][:2]
                require(x>=0 and y>=0 and x<864 and y<576 and not x%72 and not y%72,"SPECIAL_CELL")
                coords.append((1+y//72,1+x//72,c,k,j))
        require(len({(r,c,k,j):True for r,c,_,k,j in coords})==len(coords),"SPECIAL_DUPLICATE")
        selected=mounted_selection(groups)
        current=mounted_selection({j:c for (k,j),c in pages.items() if k==selected})
        # Count actual child vectors, not the maximum capacity of the deck.
        # A missing deck or an unresolved page root has no trustworthy total.
        sizes=[]
        counts=[]
        for k in range(1,17):
            refs=[g for (tier,_),g in grids.items() if tier==k]
            sizes.append(len(refs))
            total=None
            if k in decks and len(children[decks[k]])==len(refs):
                total=0
                for g in refs:
                    total+=len(cells[g])
            counts.append(total)
        # The tier counter bar is a sibling of the page decks, not part
        # of any subpage. Never derive quantities from the active marker.
        bar=mounted_path({0:root},[0]).get(0) if None in counts else None
        icons={i+1:c for i,c in special_children([bar],False)[bar]} if bar else {}
        labels=mounted_path(icons,[3,0]) if len(icons)==16 and None in counts else {}
        values=dict(zip(labels.keys(),decimal_labels(labels.values())))
        info.update(group=selected,page=current,mountedPages=sizes,mountedCounts=counts,
                    deckSizes=[len(children[decks[k]]) if k in decks else None for k in range(1,17)],
                    tierCounts=[values.get(k) for k in range(1,17)])
        chain=(chain,decks,pages,bar,icons,labels)
    entities=batch([(p+1248,"pointer") for _,_,p,_,_ in coords])
    require(all(entities),"SPECIAL_ENTITY")
    require(len({ptr(e):True for e in entities})==len(coords),"DUPLICATE_ENTITY")
    return (chain,root,parent,groups,grids),coords,info,entities

def mounted_result(slot,kind,pid):
    before=mounted_view(slot,kind)
    entities=before[3]
    keys=metadata(entities) if entities else []
    fields=item_fields(entities,keys) if entities else []
    require(before==mounted_view(slot,kind),"SPECIAL_CHANGED")
    if not entities:
        return dict(processId=pid,status="NO_VISIBLE_ITEMS",special=before[2])
    require(keys==metadata(entities),"METADATA_CHANGED")
    items=[]
    for f,(r,c,_,k,j),key in zip(fields,before[1],keys):
        item=dict(f,row=r,column=c,width=1,height=1,metadataKey=key)
        if j:
            item.update(group=k,page=j)
        elif k and item.get("skillLevel",k)==k:
            item.update(skillLevel=k,missing=[v for v in f["missing"] if v!="skillLevel"])
        items.append(item)
    return dict(processId=pid,status="PARTIAL_ITEMS",items=items,special=before[2])

def special_grid(root,kind):
    if kind=="WAYSTONES":
        parent=special_walk(root,[1],"GROUP_PARENT")
        group,node=special_one(special_children([parent])[parent],stage="GROUP")
        deck=special_walk(node,[0,1],"MAP_DECK")
    else:
        bar=special_walk(root,[2],"COUNTER_BAR")
        group=-1
        deck=special_walk(root,[0,0,1],"FRAGMENT_DECK")
    page,node=special_one(special_children([deck])[deck],stage="PAGE")
    grid=special_walk(node,[0],"GRID")
    if kind=="FRAGMENTS":
        grid=special_walk(grid,[0],"INNER_GRID")
    require(special_boxes([grid])[grid][2:]==[864,576],"SPECIAL_GRID")
    tiles=[p for _,p in special_children([grid])[grid]]
    coords=[]
    for p,box in special_boxes(tiles).items():
        x,y,w,h=box
        require(w==72 and h==72 and x>=0 and y>=0 and x<864 and y<576 and not x%72 and not y%72,"SPECIAL_CELL")
        coords.append((1+y//72,1+x//72,p))
    info=dict(group=group+1,page=page+1)
    if kind=="FRAGMENTS":
        info.update(counters=special_counters(bar))
    return coords,info,(deck,node,grid)

def special_gems(root,window):
    # The UI canvas is virtualized: local y is unchanged by scrolling.
    # Only snapshot owns the measured top and continuous validated overlap.
    # The public single-page Action cannot supply this witness.
    require(window!=None,"GEM_CLIP")
    first,ys,counts=window["start"],window["centres"],window["counts"]
    require(len(ys)==len(counts) and ys and ys[0]>=284 and ys[-1]<=977,"GEM_CLIP")
    viewport=special_walk(root,[1,0])
    canvas=special_walk(viewport,[1])
    box=special_boxes([viewport,canvas])
    require(box[viewport][3]==826 and box[canvas][2]==849,"GEM_VIEW")
    groups=[p for _,p in special_children([canvas])[canvas]]
    lines=[]
    # Measure group frames, never dereference an offscreen group's inventory.
    for top,h,p in sorted([(b[1],b[3],p) for p,b in special_boxes(groups).items()]):
        require(h>=119 and (h-48)%71==0 and h<=3100,"GEM_GROUP")
        for j in range((h-48)//71):
            lines.append((top+48+j*71,p,j))
    require(first+len(ys)<=len(lines),"GEM_RANGE")
    selected=lines[first:first+len(ys)]
    for i,y in enumerate(ys):
        if i:
            delta=selected[i][0]-selected[i-1][0]
            require(delta in [71,119] and abs((y-ys[i-1])*10-delta*9)<=16,"GEM_PITCH")
    shown={p:True for _,p,_ in selected}
    group_children=special_children(shown.keys())
    grids={special_one(v,1)[1]:p for p,v in group_children.items()}
    targets={(p,j):i+1 for i,(_,p,j) in enumerate(selected)}
    cells={}
    totals=[0]*len(ys)
    for grid,kids in special_children(grids.keys()).items():
        for p,b in special_boxes([p for _,p in kids]).items():
            row=targets.get((grids[grid],b[1]//71))
            if not row:
                continue
            require(b[2:]==[71,71] and b[1]%71==0 and b[0]>=0 and b[0]%71==0 and b[0]<852,"GEM_CELL")
            cells[p]=(row,1+b[0]//71)
            totals[row-1]+=1
    if totals!=counts:
        job.fail(code="PAGE_GEM_CLIP",message="Row %d expected=%s observed=%s"%(first+1,counts,totals))
    coords=[]
    for p,kids in special_children(cells.keys()).items():
        _,node=special_one(kids,0)
        coords.append((cells[p][0],cells[p][1],node))
    # The heading occupies the strip above the first row only. Never
    # follow a heading scrolled past the top edge or a clipped title.
    headers={i:special_walk(special_one(group_children[p],0)[1],[0]) for i,(_,p,j) in enumerate(selected) if j==0 and ys[i]>=322}
    levels=[0]*len(ys)
    for i,caption in item_text({i:p+856 for i,p in headers.items()}).items():
        text=caption.strip().replace(" ","")
        if text.startswith("等級") and text[len("等級"):].isdigit() and len(text)<=len("等級")+2 and 1<=int(text[len("等級"):]) and int(text[len("等級"):])<=40:
            levels[i]=int(text[len("等級"):])
    return coords,dict(visibleRows=len(ys),levels=levels,continuations=[j>0 for _,_,j in selected])

def special_view(slot,kind,section,window):
    _,chain,nodes=item_container(slot,PATH[:8])
    require(nodes,"SPECIAL_ROOT")
    root=nodes[0]
    grouped=kind=="WAYSTONES" or (kind=="FRAGMENTS" and section>1)
    require(batch([(root+360,"u32")])[0]&2048,"SPECIAL_ROOT_HIDDEN" if grouped or kind=="GEMS_VISIBLE" else "FIXED_ROOT_HIDDEN")
    chain=(chain,root)
    require(special_boxes([root])[root][2:]==([933,933] if kind=="GEMS_VISIBLE" else [936,936]),"SPECIAL_LAYOUT")
    if kind=="GEMS_VISIBLE":
        coords,info=special_gems(root,window)
    elif grouped:
        coords,info,deck=special_grid(root,kind)
        chain=(chain,deck)
    else:
        coords,info,panel=special_fixed(root,kind)
        chain=(chain,panel)
    require(len({(r,c):True for r,c,_ in coords})==len(coords),"SPECIAL_DUPLICATE")
    entities=batch([(p+1248,"pointer") for _,_,p in coords])
    require(all([e for e in entities]),"SPECIAL_ENTITY")
    return chain,coords,info,entities

def special_result(slot,kind,section,pid,window,inspect=None):
    pre=special_view(slot,kind,section,window)
    entities=pre[3]
    keys=metadata(entities) if entities else []
    fields=item_fields(entities,keys)
    evidence={}
    if inspect:
        matches=[i for i,(r,c,p) in enumerate(pre[1]) if r==inspect["row"] and c==inspect["column"]]
        require(len(matches)==1,"TIP_SLOT")
        i=matches[0]
        lines=special_lines(pre[1][i][2])
        item_corruption(fields[i],lines)
        evidence["lines"]=lines[:32]
    require(pre==special_view(slot,kind,section,window),"SPECIAL_CHANGED")
    if not entities:
        return dict(processId=pid,status="NO_VISIBLE_ITEMS",special=pre[2])
    require(keys==metadata(entities),"METADATA_CHANGED")
    items=[dict(f,row=r,column=c,width=1,height=1,metadataKey=k) for f,(r,c,_),k in zip(fields,pre[1],keys)]
    return dict(evidence,processId=pid,status="PARTIAL_ITEMS",items=items,special=pre[2])

def special_tip(owner):
    # Only the explicitly visible slot's attached tooltip. No global UI text.
    first,last=batch([(owner+288,"pointer"),(owner+296,"pointer")])
    if first==last:
        return None
    require(ptr(last)>ptr(first) and last-first<=256,"TIP_VECTOR")
    tip=pointer(first)
    own,back=batch([(tip+8,"pointer"),(tip+184,"pointer")])
    if own!=tip or back!=owner:
        return None
    return tip

def special_lines(owner):
    lines=read_lines(owner)
    require(lines==read_lines(owner),"TIP_CHANGED")
    return lines

def read_lines(owner):
    tip=special_tip(owner)
    if not tip:
        return []
    nodes,seen=[tip],{}
    for _ in range(12):
        if not nodes:
            break
        require(len(nodes)+len(seen)<=384,"TIP_SIZE")
        for p in nodes:
            require(p not in seen,"TIP_CYCLE")
            seen[p]=True
        nodes=[p for v in special_children(nodes,visible_only=False).values() for _,p in v]
    require(not nodes,"TIP_DEPTH")
    labels=item_text({p:p+856 for p in seen},multiline=True)
    require(special_tip(owner)==tip,"TIP_CHANGED")
    return item_tip_lines(labels.values())

def special_inspect(owner,entity,row,evidence):
    lines=special_lines(owner)
    evidence["lines"]=lines[:32]
    item_corruption(row,lines)
    if row["identification"]!="UNKNOWN" or not row.get("baseName"):
        return
    if not lines:
        return
    if not item_tip_evidence(lines,row["baseName"]):
        return
    mods=item_components([entity])["Mods"]
    if not mods:
        return
    addr=mods[0]+144
    word=batch([(addr,"u32")])
    require(word[0] not in [0,1],"ITEM_IDENTIFICATION_CHANGED")
    candidate=dict(row)
    item_title_words(mods,[candidate])
    title=candidate.get("name")
    if not title or title==row["baseName"] or len([v for v in lines if v==title])!=1:
        return
    item_affixes(mods,[candidate])
    require(batch([(addr,"u32")])==word and special_lines(owner)==lines,"TIP_CHANGED")
    candidate["identification"]="IDENTIFIED"
    candidate["missing"]=[k for k in row["missing"] if k not in candidate]
    row.update(candidate)

def special_quote(owner,row):
    lines=special_lines(owner)
    if not lines:
        return
    amounts=[v[:-1] for v in lines if v.endswith("x") and v[:-1].isdigit() and len(v)<=9]
    currencies=[v for v in lines if v in ["神聖石","崇高石","混沌石"]]
    if len(amounts)==1 and len(currencies)==1 and len([v for v in lines if v=="詢求價格"])==1 and int(amounts[0])>0:
        row["price"]=dict(amount=amounts[0],currency=currencies[0])
    item_corruption(row,lines)
    if row.get("rarity")=="MAGIC":
        titles=[v for v in lines if row.get("baseName") and row["baseName"] in v and len(v)<=96]
        if len(titles)==1:
            row["name"]=titles[0]
    row["missing"]=[k for k in row["missing"] if k not in row]

def main(ctx):
    pid = ctx.inputs["expectedProcessId"]
    image = observer.memory.modules()
    require(image["process"]["pid"] == pid, "PID")
    modules = [m for m in image["modules"] if m["name"] == "PathOfExileSteam.exe"]
    require(len(modules) == 1, "MODULE")
    slot = state_slot(modules[0])
    if slot == None:
        return dict(processId=pid, status="NO_SIGNATURE")
    surface = ctx.inputs.get("surface","STASH")
    layout = ctx.inputs.get("layout","AUTO")
    if ctx.inputs.get("entryTree"):
        tree=item_container(slot,PATH[:8])
        require(tree==item_container(slot,PATH[:8]),"SURFACE_CHANGED")
        return dict(processId=pid,status="TREE_PRESENT" if tree[2] else "TREE_MISSING")
    if ctx.inputs.get("mounted"):
        return mounted_result(slot,layout,pid)
    if layout not in ["AUTO","QUAD","NORMAL"]:
        return special_result(slot,layout,ctx.inputs.get("section",1),pid,ctx.inputs.get("window"),ctx.inputs.get("inspectAt"))
    path = PATH
    unit,cols,rows = 1400.0/36,24,24
    if surface == "BACKPACK":
        path = BAG_PATH
        if ctx.inputs.get("visibleBag") and ctx.inputs.get("surfaceOnly"):
            path,proof=visible_bag(slot)
            require(visible_bag(slot)==(path,proof),"BAG_CHANGED")
            result=dict(processId=pid,status="SURFACE_VISIBLE" if path else "SURFACE_HIDDEN")
            if path==SIDE_BAG_PATH:
                result["sideBag"]=True
            return result
        unit,cols,rows = 78.0,12,5
    elif surface == "SHOP":
        path = [38,2,0,0,0,1,1,0,0,1,1,0,0,0]
        unit,cols,rows = 1400.0/18,12,12
    elif layout == "NORMAL":
        unit,cols,rows = 1400.0/18,12,12
    if ctx.inputs.get("surfaceOnly"):
        route=PATH[:8] if surface=="STASH" else path
        evidence=container(slot,route,True)
        require(evidence==container(slot,route,True),"SURFACE_CHANGED")
        return dict(processId=pid,status="SURFACE_VISIBLE" if evidence[1] else "SURFACE_HIDDEN")
    inspect_focus=ctx.inputs.get("inspectFocused",False)
    before = observe(slot,path,inspect_focus)
    if before[1]==SIDE_BAG_PATH:
        unit=1400.0/18
    distinct = surface != "STASH" or layout != "AUTO"
    occupied, entities, items = {}, {}, []
    for j,(x,y,w,h,entity) in enumerate(before[3]):
        if not entity:
            continue
        if surface in ["BACKPACK","SHOP"]:
            if any([abs(v/unit-int(v/unit+0.5)) >= 0.125 for v in [x,y,w,h]]):
                shapes = [[int(max(-9999,min(9999,v/unit*100))) for v in r[:4]]+[bool(r[4])] for r in before[3][:8]]
                job.fail(code="PAGE_GEOMETRY",message="Visible node %d of %d, bounds in hundredths and entity presence %s" % (j,len(before[3]),shapes))
        col,row,width,height = [units(v,unit,k,j) for k,v in zip(["x","y","w","h"],[x,y,w,h])]
        require(width > 0 and height > 0 and col+width <= cols and row+height <= rows, "EXTENT")
        if col%2 or row%2 or width%2 or height%2:
            distinct = True
        require(ptr(entity,"POINTER_ENTITY_%d"%j) not in entities, "DUPLICATE_ENTITY")
        entities[entity] = True
        for r in range(row,row+height):
            for c in range(col,col+width):
                require((r,c) not in occupied, "OVERLAP")
                occupied[(r,c)] = True
        items.append(dict(row=row+1,column=col+1,width=width,height=height,identification="UNKNOWN"))
    if distinct:
        require(all([it["width"] <= 2 and it["height"] <= 4 for it in items]), "SIZE")
    else:
        require(all([it["width"] <= 4 and it["height"] <= 8 for it in items]), "SIZE")
    keys = metadata(entities.keys()) if distinct else []
    fields = item_fields(entities.keys(),keys) if distinct and ctx.inputs.get("details") else []
    evidence={}
    if fields and (inspect_focus or "quoteAt" in ctx.inputs or "inspectAt" in ctx.inputs):
        owners={v[4]:p for v,p in zip(before[3],before[2]) if v[4]}
        if inspect_focus:
            matched=[i for i,p in enumerate(owners.values()) if p==before[4]]
            evidence["lines"]=[]
            if matched:
                it=items[matched[0]]
                evidence["focusedAt"]=dict(row=it["row"],column=it["column"])
        else:
            point=ctx.inputs.get("quoteAt",ctx.inputs.get("inspectAt"))
            matched=[i for i,it in enumerate(items) if it["row"]==point["row"] and it["column"]==point["column"]]
            require(len(matched)==1,"TIP_SLOT")
        if matched:
            i=matched[0]
            entity=entities.keys()[i]
            if surface=="SHOP":
                special_quote(owners[entity],fields[i])
            else:
                special_inspect(owners[entity],entity,fields[i],evidence)
    require(observe(slot,path,inspect_focus) == before, "CHANGED")
    if keys:
        require(metadata(entities.keys()) == keys, "METADATA_CHANGED")
    if not items:
        return dict(processId=pid,status="NO_VISIBLE_ITEMS")
    if not distinct:
        return dict(processId=pid,status="AMBIGUOUS_SCALE")
    for i,key in enumerate(keys):
        items[i]["metadataKey"] = key
        if fields:
            items[i].update(fields[i])
    return dict(evidence,processId=pid,status="PARTIAL_ITEMS",items=items)
