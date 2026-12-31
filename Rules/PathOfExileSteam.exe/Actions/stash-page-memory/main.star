# One reviewed visible UI path, no tree search.
PATH = [37, 2, 0, 0, 0, 1, 1, 0, 0, 0]
STATE_REF = "48 39 2D ?? ?? ?? ?? 0F 85 ?? ?? ?? ?? B9 ?? ?? ?? ?? E8 ?? ?? ?? ?? 48 8B F8 48 89 44 24 50"

def require(ok, code):
    if not ok:
        job.fail(code="PAGE_" + code, message="Unverified personal stash observation")

def ptr(n):
    require(n >= 65536 and n < 0x7ffffffff000 and n % 8 == 0, "POINTER")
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
                    row["bytesRead"] == req.get("length", 8 if req["type"] == "pointer" else 2 if req["type"] == "u16" else 4), "READ")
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

def container(slot):
    game = pointer(slot)
    active = pointer(game+16)
    state = pointer(active)
    node = pointer(state+0x308)
    chain = [game, active, state]
    for depth, index in enumerate(PATH + [None]):
        require(node not in chain, "CYCLE")
        own, flags = batch([(node+8, "pointer"), (node+360, "u32")])
        require(own == node and (not depth or flags & 2048), "PATH")
        first, end = batch([(node+16, "pointer"), (node+24, "pointer")])
        chain.extend([node, first, end])
        if index == None and first == 0 and end == 0:
            return chain, []
        count = (ptr(end)-ptr(first))//8
        require(count >= 0 and count <= (576 if index == None else 1024), "VECTOR")
        if index == None:
            nodes = batch([(first+i*8, "pointer") for i in range(count)])
            require(len({ptr(x): True for x in nodes}) == count, "DUPLICATE")
            return chain, nodes
        require(index < count, "PATH_INDEX")
        node = pointer(first+index*8)

def observe(slot):
    chain, nodes = container(slot)
    checks = batch([(p+off, kind) for p in nodes for off,kind in [(8,"pointer"),(360,"u32")]])
    for i,p in enumerate(nodes):
        require(checks[2*i] == p, "SELF")
    visible = [p for i,p in enumerate(nodes) if checks[2*i+1] & 2048]
    fields = [(256,"f32"),(260,"f32"),(624,"f32"),(628,"f32"),(1248,"pointer")]
    raw = batch([(p+off, kind) for p in visible for off,kind in fields])
    return chain, nodes, visible, [raw[i:i+5] for i in range(0,len(raw),5)]

def units(value):
    scaled = value*36/1400
    n = int(scaled+0.5)
    require(n >= 0 and n <= 24 and abs(scaled-n) < 0.125, "GEOMETRY")
    return n

def metadata(entities):
    details = batch([(e+8,"pointer") for e in entities])
    headers = batch([(ptr(d)+off,"pointer") for d in details for off in [8,24]])
    fields = []
    for i in range(0,len(headers),2):
        p,n = headers[i:i+2]
        require(n >= 16 and n <= 200, "KEY_LENGTH")
        fields.append((ptr(p),2*n))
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

def main(ctx):
    pid = ctx.inputs["expectedProcessId"]
    image = observer.memory.modules()
    require(image["process"]["pid"] == pid, "PID")
    modules = [m for m in image["modules"] if m["name"] == "PathOfExileSteam.exe"]
    require(len(modules) == 1, "MODULE")
    slot = state_slot(modules[0])
    if slot == None:
        return dict(processId=pid, status="NO_SIGNATURE")
    before = observe(slot)
    distinct = False
    occupied, entities, items = {}, {}, []
    for x,y,w,h,entity in before[3]:
        col,row,width,height = units(x),units(y),units(w),units(h)
        require(width > 0 and height > 0 and col+width <= 24 and row+height <= 24, "EXTENT")
        if col%2 or row%2 or width%2 or height%2:
            distinct = True
        require(ptr(entity) not in entities, "DUPLICATE_ENTITY")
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
    require(observe(slot) == before, "CHANGED")
    if not items:
        return dict(processId=pid,status="NO_VISIBLE_ITEMS")
    if not distinct:
        return dict(processId=pid,status="AMBIGUOUS_SCALE")
    for i,key in enumerate(keys):
        items[i]["metadataKey"] = key
    return dict(processId=pid,status="PARTIAL_ITEMS",items=items)
