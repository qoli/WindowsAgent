def read(boxes):
    refs = [dict(x=x*3//4,y=y*3//4,w=w*3//4,h=h*3//4) for x,y,w,h in boxes]
    r = observer.screen.read_regions(regions=refs,sampling="native")
    f,parts = r["frame"],r["regions"]
    fg = f["foreground"]
    if (not fg["processId"] or fg["executableName"].lower() != "pathofexilesteam.exe" or
        (f["width"],f["height"]) != (2560,1440) or r["sampling"] != "native" or len(parts) != len(boxes)):
        return job.fail(code="MERCHANT_FRAME",message="Unexpected shop frame")
    data = []
    for i,p in enumerate(parts):
        b,m = p["physicalRegion"],p["image"]
        if ((b["left"],b["top"],b["width"],b["height"]) != boxes[i] or
            (m["width"],m["height"]) != boxes[i][2:] or m["encoding"] != "rgb24-packed" or
            len(m["pixels"]) != b["width"]*b["height"]):
            return job.fail(code="MERCHANT_REGION",message="Invalid shop pixels")
        data.append(m["pixels"])
    return dict(processId=fg["processId"],capturedAt=f["capturedAt"],source="resident-wgc"), data

def caption(p,w,expected,gold):
    counts=[0]*len(expected)
    for i,v in enumerate(p):
        if v//65536>175 and v//256%256>165 and v%256>(105 if gold else 145):
            counts[(i%w)//4]+=1
    return all([abs(c-counts[i])<=9 for i,c in enumerate(expected)])

def dialogue(near,band):
    if band not in [0,1] or (near and band!=0):
        return job.fail(code="MERCHANT_DIALOGUE_BAND",message="Invalid dialogue search band")
    # Find the long horizontal stroke across Manage Shop. Its right
    # edge fixes x independently of the NPC's position in the world.
    l,t,w,h=(1696,1060,140,60) if near else (1656,984-124*band,352,124)
    first,parts=read([(l,t,w,h)])
    hits=[]
    for y in range(h):
        row="".join(["1" if v//65536>175 and v//256%256>165 and v%256>105 else "0" for v in parts[0][y*w:(y+1)*w]])
        if row.count("1")<72:
            continue
        start=95
        for _ in range(40):
            end=row.find("10000",start)
            if end<0:
                break
            start=end+5
            if ("1" not in row[end-95:end-91] and row[end-95:end+1].count("1")>=72 and
                row[end-18:end+1].count("1")>=16):
                hits.append((l+end-95,t+y-6))
    report=dict(first,matched=False,x=0,y=0,candidates=len(hits),bounds=[l,t,w,h])
    if not hits:
        return dict(report,reason="NO_MANAGE_ANCHOR")
    if len(hits)>2:
        return dict(report,reason="AMBIGUOUS")
    boxes=[]
    for x,y in hits:
        # The expanded band locates only the stroke at y+6. The next
        # frame independently covers all three captions, even on row 0.
        if x<=l or x+100>=l+w or (near and (y<=t or y+28>=t+h)):
            return dict(report,reason="EDGE")
        left,top=x//4*4,y//4*4-4
        boxes.extend([(left-296,top-120,64,40),(left,top-36,108,36),(left,top,108,36)])
    # All candidates share one verification frame. Two complete triples
    # plus the large search crop fit within the 64512-pixel budget.
    r,raw=read(boxes)
    if r["processId"]!=first["processId"] or r["capturedAt"][:-1]<first["capturedAt"][:-1]:
        return job.fail(code="MERCHANT_DIALOGUE_FRAME",message="Dialogue frame changed process or regressed")
    report["capturedAt"]=r["capturedAt"]
    valid=[]
    for i,point in enumerate(hits):
        reason=triple(raw[3*i:3*i+3],point[0],point[1])
        if reason=="MATCH":
            valid.append(point)
    if len(valid)!=1:
        return dict(report,reason="AMBIGUOUS" if valid else reason)
    x,y=valid[0]
    return dict(report,matched=True,x=x+50,y=y+14,reason="MATCH")

def triple(raw,x,y):
    left,top=x//4*4,y//4*4-4
    d=[None]
    for i,w,h,stride in [(1,100,28,108),(2,100,28,108)]:
        offset=(y-top)*stride+x-left
        d.append([raw[i][offset+j*stride+k] for j in range(h) for k in range(w)])
    # Require the NPC name, currency exchange and Manage Shop in order.
    name=False
    for dx in [0,-1,1]:
        offset=(y-top)*64+x-left+4+dx
        pixels=[raw[0][offset+j*64+k] for j in range(32) for k in range(56)]
        if caption(pixels,56,[2,29,38,43,35,30,21,5,22,22,51,30,28,25],False):
            name=True
            break
    exchange=caption(d[1],100,[0,18,53,49,61,58,38,11,64,43,54,63,9,27,41,39,41,33,6,39,52,52,53,34,0],True)
    manage=caption(d[2],100,[0,8,59,54,55,59,20,18,48,46,63,52,30,49,46,42,52,55,6,51,40,54,40,37,0],True)
    reason="NAME" if not name else ("EXCHANGE" if not exchange else ("MANAGE" if not manage else "MATCH"))
    return reason

def match(rows,x,y,horizontal,vertical):
    if x<12 or x+60>len(rows[0]) or y<0 or y+23>len(rows):
        return False
    errors=0
    for j,n in enumerate(horizontal):
        line=rows[y+j]
        # The last two glyphs of the guild stash cannot pass isolation.
        if "1" in line[x-11:x] or "1" in line[x+48:x+59]:
            return False
        errors+=abs(line[x:x+48].count("1")-n)
        if errors>55:
            return False
    for i,n in enumerate(vertical):
        left=x+4*i
        total=0
        for j in range(23):
            total+=rows[y+j][left:left+4].count("1")
        if abs(total-n)>12:
            return False
    return True

def possible_ink(p,width):
    # Isolated 48px windows have 11 dark columns on either side.
    # Enumerate every possible first lit column after such a margin.
    rows=["".join(["1" if min(v//65536,v//256%256,v%256)>160 else "0" for v in p[j*width:(j+1)*width]]) for j in range(4)]
    union="".join(["1" if rows[0][i]=="1" or rows[1][i]=="1" or rows[2][i]=="1" or rows[3][i]=="1" else "0" for i in range(width)])
    largest,start=0,0
    for _ in range(width//12+1):
        i=union.find("000000000001",start)
        if i<0:
            break
        start=i+12
        for x in range(min(width-60,i+11),max(11,i-37),-1):
            if "1" in union[x-11:x]:
                break
            if "1" in union[x+48:x+59]:
                continue
            count=0
            for row in rows:
                count+=row[x:x+48].count("1")
            largest=max(largest,count)
            if largest>=65:
                return largest
    return largest

def ange_support(rows,x,y):
    # Pool eight 6x6 tiles. The first six profile rows contain 141 lit
    # pixels before the same 55-pixel total error allowance as match().
    total=0
    for left in range(x,x+48,6):
        for line in rows[y:y+6]:
            total+=line[left:left+6].count("1")
    return total>=141-55

def band_id(i):
    # Preserve IDs 0..13 for the original search. -2 and -1 are above it.
    return i+16 if i<0 else i

def scan(left,top,part,horizontal,width,stride,last,first):
    # Every 23-row origin in the search domain contains one full 4-row strip.
    if part not in [0,1]:
        return job.fail(code="MERCHANT_SCAN_PART",message="Invalid scan half")
    # At most sixteen strips per batch, including the upper Ange extension.
    indices=range(13) if part==0 else range(13,28)
    if first<0:
        indices=range(-3,13) if part==0 else [-4]+list(indices)
    boxes=[(left,top+4+20*i,width,4) for i in indices]
    r,parts=read(boxes)
    bounds=[horizontal[i]+horizontal[i+1]+horizontal[i+2]+horizontal[i+3]-55 for i in range(20)]
    candidates={}
    for j,i in enumerate(indices):
        upper=possible_ink(parts[j],width)
        for offset,minimum in enumerate(bounds):
            y=4+20*i-offset
            if upper>=minimum and first*stride<=y and y<=541:
                candidates[band_id(min(last,y//stride))]=True
                if y//stride>first and y%stride<=1:
                    candidates[band_id(y//stride-1)]=True
    return dict(r,matched=False,x=0,y=0,bands=sorted(candidates.keys()))

def main(ctx):
    a=ctx.inputs
    if a["kind"] in ["DIALOGUE","DIALOGUE_NEAR"]:
        return dialogue(a["kind"]=="DIALOGUE_NEAR",a["band"])
    stash=a["kind"] in ["STASH","STASH_SCAN"]
    left,top=(688,148) if stash else (1320,536)
    if stash:
        horizontal=[4,6,27,28,12,21,38,28,22,32,25,24,22,33,25,21,34,22,30,29,21,22,19]
        vertical=[23,63,58,59,54,7,32,39,49,77,46,38]
        anchor,offset=6,1
    else:
        horizontal=[6,16,38,33,31,17,15,23,25,18,30,29,15,17,15,25,27,15,18,21,26,25,10]
        vertical=[31,45,55,42,42,21,25,28,63,59,46,38]
        anchor,offset=2,2
    # Both labels use the same 64,512-pixel band budget.
    width,stride,last=1008,40,13
    first=0 if stash else -2
    if a["kind"].endswith("_SCAN"):
        return scan(left,top,a["band"],horizontal,width,stride,last,first)
    band=a["band"] if a["band"]<=last else a["band"]-16
    if band<first:
        return job.fail(code="MERCHANT_SIGN_BAND",message="Band outside label search")
    height=min(stride+24,564-stride*band)
    top+=stride*band
    r,parts=read([(left,top,width,height)])
    rows=[]
    for j in range(height):
        rows.append("".join(["1" if min(v//65536,v//256%256,v%256)>160 else "0" for v in parts[0][j*width:(j+1)*width]]))
    hits=[]
    for y in range(height-22):
        row=rows[y+anchor]
        start=0
        for _ in range(width//11+1):
            pos=row.find("00000000001",start)
            if pos<0:
                break
            start=pos+11
            # The first lit pixel proposes a box, not its exact origin.
            # For Ange a one-pixel edge variation must be corroborated
            # by ink at both ends of the complete isolated glyph pair.
            origin=pos+10-offset
            for x in ([origin] if stash else [origin,origin+1,origin-1]):
                if x<12 or x+60>width:
                    continue
                if row[x:x+48].count("1")<28 and (stash or not ange_support(rows,x,y)):
                    continue
                if x!=origin and not (any([line[x]=="1" for line in rows[y:y+23]]) and
                                      any([line[x+47]=="1" for line in rows[y:y+23]])):
                    continue
                if match(rows,x,y,horizontal,vertical):
                    hits.append((left+x+24,top+y+11))
    if len(hits)>1:
        return job.fail(code="MERCHANT_SIGN_AMBIGUOUS",message="Multiple isolated signs")
    x,y=hits[0] if hits else (0,0)
    return dict(r,matched=bool(hits),x=x,y=y)
