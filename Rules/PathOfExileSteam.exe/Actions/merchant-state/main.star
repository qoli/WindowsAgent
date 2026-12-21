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

def cell(pixels):
    dark,mid,bright,color,blue,red = 0,0,0,0,0,0
    for y in range(0,56,2):
        for x in range(0,56,2):
            v = pixels[y*56+x]
            r,g,b = v//65536,v//256%256,v%256
            if b>max(r,g)+28:
                blue += 1
            elif r>max(g,b)+28:
                red += 1
            total = r+g+b
            if total < 24:
                dark += 1
            if 48 <= total and total < 100:
                mid += 1
            if total > 150:
                bright += 1
            if max(r,g,b)-min(r,g,b)>26:
                color += 1
    if 50 <= dark and dark <= 124 and 440 <= mid and mid <= 600 and bright <= 4 and color <= 2:
        return "EMPTY"
    if color > 350 and dark < 130:
        return "OCCUPIED"
    if max(blue,red)>=40 and color>200 and bright>200 and dark<100:
        return "ICON"
    return "UNKNOWN"

# Compare broad vertical stroke densities on light backgrounds. Require
# both title glyphs, the separator gap and the entire earnings caption.
def signature(pixels, width, strip, threshold, expected, tolerance):
    counts = [0 for _ in expected]
    for i,v in enumerate(pixels):
        x = (i%width)//strip
        if x<len(counts) and v//256%256<threshold:
            counts[x] += 1
    return all([abs(n-expected[i])<=tolerance for i,n in enumerate(counts)])

def header(data):
    if not signature(data[2],72,10,120,[21,64,62,22,44,42,2],12):
        return "UNKNOWN"
    if not signature(data[3],184,8,135,[29,55,68,35,72,80,3,0,8,28,50,39,28,42,69,25,78,70,42,67,57,29,9],15):
        return "UNKNOWN"
    active = len([p for p in data[0] if p//65536>165 and p//65536>p//256%256+25 and p//256%256>p%256+24])
    orange = len([p for p in data[1] if p//65536>200 and 90<p//256%256 and p//256%256<200 and p%256<50])
    # Require the open upper arc and closed lower bowl of the selected 6.
    lit = [(i%48+420,i//48+180) for i,p in enumerate(data[1]) if p//256%256>210]
    if (active<350 or orange<1100 or not 30<=len(lit) or len(lit)>68 or
        any([x<437 or x>449 or y<185 or y>203 or (x>=443 and 189<=y and y<=192) or
             (442<=x and x<=445 and 195<=y and y<=199) for x,y in lit])):
        return "UNKNOWN"
    for l,t,r,b in [(442,185,446,187),(438,189,441,192),(442,193,445,194),(446,195,448,199),(438,195,440,198),(442,201,445,203)]:
        if not any([l<=x and x<=r and t<=y and y<=b for x,y in lit]):
            return "UNKNOWN"
    return "SHOP"

def shop(data):
    if header(data)!="SHOP":
        return "UNKNOWN"
    cells = [cell(p) for p in data[4:]]
    if all([c=="EMPTY" for c in cells]):
        return "EMPTY"
    # One non-origin quadrant can be mostly neutral glove/armour art.
    # Require positive icon evidence there and full colour on the other three.
    if len(cells)==4 and cells[0]=="OCCUPIED" and len([v for v in cells if v=="OCCUPIED"])==3 and "ICON" in cells:
        return "OCCUPIED"
    # Socket rims can mask the middle row only. Both outer rows must
    # independently pass the full threshold, with positive icon evidence inside.
    for i,c in enumerate(cells):
        if c!="OCCUPIED" and not (len(cells)==6 and i in [2,3] and c=="ICON"):
            return "UNKNOWN"
    return "OCCUPIED"

def number_length(p,button):
    # One 13px advance per digit, followed by a possible blinking caret.
    if len([v for v in button if v//65536>193 and v//256%256>173 and v%256<160])<380:
        return "UNKNOWN"
    if any([v//65536>170 and v//256%256>90 and v//65536>v//256%256+40 for v in p]):
        return "UNKNOWN"
    lit=[(i%60,i//60) for i,v in enumerate(p) if v//256%256>140]
    for n in range(1,5):
        end=5+13*n
        if any([x<5 or x>end or (x!=end and (y<4 or y>26)) for x,y in lit]):
            continue
        if len([1 for x,y in lit if x==end]) not in [0,30,31,32]:
            continue
        valid=True
        for k in range(n):
            cells=[y for x,y in lit if x>=5+13*k and x<18+13*k]
            if len(cells)<42 or len(cells)>155 or min(cells)>8 or max(cells)<21:
                valid=False
        if valid:
            return "LEN"+str(n)
    return "UNKNOWN"

# 13 x 19 native editor glyph, partitioned into 3 x 3 blocks with
# partial blocks on the right and bottom edges. Compare all ten profiles
# independently of the requested quote. Keep the 1–3 stroke checks.
DIGIT_PROFILES = [
    ("ZERO","05610441606109060090530701773000000"),
    ("ONE","15400156000360003600036002786000000"),
    ("TWO","37710314600036000720064005966000000"),
    ("THREE","37730213600265003750100905676002200"),
    ("FOUR","00520049301773066750668700063000000"),
    ("FIVE","26640340003761011180000805673001100"),
    ("SIX","05750460206562065280530901766000200"),
    ("SEVEN","46660004500080002600044000630000000"),
    ("EIGHT","16630341712745036750600903656001200"),
    ("NINE","16610622606119037690001704672002100"),
]

# Same glyph, heavier raster on the tall dialog. Rank each digit once,
# keeping the same confidence and distinct-runner-up requirements.
TALL_VARIANTS={"ZERO":"16710542706309063090631802874001200"}

def sum_delta(blocks,shape):
    error=0
    for i,n in enumerate(blocks):
        error+=abs(n-int(shape[i]))
    return error

def native_digit(ink,tall=False):
    if not ink or min([y for x,y in ink])<6 or max([y for x,y in ink])>24:
        return "UNKNOWN"
    if not any([y<=7 for x,y in ink]) or not any([y>=23 for x,y in ink]):
        return "UNKNOWN"
    blocks=[0]*35
    for x,y in ink:
        blocks[(y-6)//3*5+(x-5)//3]+=1
    scores=[]
    for key,shape in DIGIT_PROFILES:
        error=sum_delta(blocks,shape)
        if tall and key in TALL_VARIANTS:
            variant=TALL_VARIANTS[key]
            error=min(error,sum_delta(blocks,variant))
        scores.append((error,key))
    best,second=sorted(scores)[:2]
    if best[0]>14 or second[0]-best[0]<12:
        return "UNKNOWN"
    return best[1]

def field(p,button,tall=False):
    for n in range(2,5):
        end=5+13*n
        if (all([len([1 for y in range(2,30) if p[y*60+x]//65536>170 and p[y*60+x]//256%256>90 and
                       p[y*60+x]//65536>p[y*60+x]//256%256+40])>=9 for x in range(5,end)]) and
            not any([v//256%256>90 for i,v in enumerate(p) if i%60<5 or i%60>=end])):
            return "FOCUSED"
    selected,caret,extra = 0,0,0
    for y in range(2,30):
        for x in range(60):
            v = p[y*60+x]
            r,g,b = v//65536,v//256%256,v%256
            if 5<=x and x<=17 and r>170 and g>90 and r>g+40:
                selected += 1
            if x==5 and g>155:
                caret += 1
            if g>90 and (x<5 or x>18):
                extra += 1
    if extra:
        return "UNKNOWN"
    if selected>250 or (caret>=26 and not any([p[y*60+x]//256%256>90 for y in range(32) for x in range(6,60)])):
        return "FOCUSED"
    if selected>4 or len([v for v in button if v//65536>193 and v//256%256>173 and v%256<160])<380:
        return "UNKNOWN"
    # White caret at x=998 can blink. Only accept one complete glyph.
    ink = [(x,y) for y in range(32) for x in range(5,18) if p[y*60+x]//256%256>140]
    # Reject a partial second glyph in the terminal caret column.
    if len([y for y in range(32) if p[y*60+18]//256%256>140]) not in [0,30,31,32]:
        return "UNKNOWN"
    digit=native_digit(ink,tall)
    if digit in ["ZERO","FOUR","FIVE","SIX","SEVEN","EIGHT","NINE"]:
        return digit
    # Three has two open bowls with a short central bar. Include the
    # curved baseline below the flat baseline of one and two.
    three=[(10,11),(7,14),(6,15),(6,15),(13,15),(13,15),(13,15),(12,15),
           (9,14),(9,14),(10,15),(13,15),(14,16),(14,16),(14,16),(13,16),
           (6,15),(7,14),(9,12)]
    expected=[(x,j+6) for j,(l,r) in enumerate(three) for x in range(l,r+1)
              if not ((j==3 and 9<=x and x<=12) or (j in [14,15] and 8<=x and x<=12))]
    if len(ink)>=76 and len(ink)<=106 and not any([y<6 or y>24 for x,y in ink]):
        if len([v for v in expected if v not in ink])+len([v for v in ink if v not in expected])<=10:
            return "THREE"
    if not ink or any([y<6 or y>23 for x,y in ink]) or len([1 for x,y in ink if y>=22])<16:
        return "UNKNOWN"
    if (all([10<=x and x<=12 for x,y in ink if 12<=y and y<22]) and
        len([1 for x,y in ink if 12<=y and y<22])>=26 and 54<=len(ink) and len(ink)<=76):
        return "ONE"
    if (all([x>=12 for x,y in ink if 13<=y and y<=16]) and
        all([x<=12 for x,y in ink if 19<=y and y<=21]) and
        len([1 for x,y in ink if x>=13 and 12<=y and y<=16])>=10 and
        len([1 for x,y in ink if x<=10 and 19<=y and y<=21])>=6 and 66<=len(ink) and len(ink)<=93):
        return "TWO"
    return "UNKNOWN"

def dimmed_tab(pixels):
    orange=len([v for v in pixels if 110<v//65536 and v//65536<188 and 40<v//256%256 and v//256%256<116 and v%256<42])
    lit=[(i%48+420,i//48+180) for i,v in enumerate(pixels) if v//256%256>146]
    if orange<1080 or len(lit)<35 or len(lit)>98 or any([x<437 or x>449 or y<185 or y>203 or (x>=443 and 189<=y and y<=192) for x,y in lit]):
        return False
    for l,t,r,b in [(442,185,446,187),(438,189,441,192),(442,193,445,194),(446,195,448,199),(438,195,440,198),(442,201,445,203)]:
        if not any([l<=x and x<=r and t<=y and y<=b for x,y in lit]):
            return False
    return True

def patch(p,x,y):
    total=0
    for j in range(y-4,y+4,2):
        for i in range(x-4,x+4,2):
            v=p[j*112+i]
            total+=3*(v//65536)+6*(v//256%256)+v%256
    return total//160

def centre_socket(target,dx,dy):
    # A single socket obscures the middle of some 2x2 shop icons.
    # Require a dark core and a contrasting rim before excluding it.
    dark,core,bright,rim=0,0,0,0
    for j in range(-28,29,4):
        for i in range(-28,29,4):
            d=i*i+j*j
            v=target[(dy+j)*112+dx+i]
            peak=max(v//65536,v//256%256,v%256)
            if d<=14*14:
                core+=1
                if peak<32:
                    dark+=1
            elif 24*24<=d and d<=30*30:
                rim+=1
                if peak>=48:
                    bright+=1
    return dark*5>=core*4 and bright*5>=rim*3

def matching_icons(target,modal,dx,dy,h):
    socket=h==2 and centre_socket(target,dx,dy)
    tall=h==3
    # Compare local means at the shop and dialog scales. Skip the cursor.
    n,sx,sy,xx,yy,xy=0,0,0,0,0,0
    # Three-row items can have two socket rims covering the middle.
    # Always measure both outer bands for this geometry, never retry a score.
    rows=range(-80,81,8) if tall else range(-56,56,8)
    # One cell has a 70px slot and 64px preview. Sample a denser
    # inset square so unrelated neighbours never enter the comparison.
    cols=range(-48,48,8)
    if h==1:
        rows=range(-24,25,4)
        cols=rows
    for j in rows:
        for i in cols:
            if (tall and abs(j)<40) or (socket and i*i+j*j<32*32):
                continue
            if i>=-8 and j>=-8 and (not tall or j<48):
                continue
            x=patch(target,dx+i,dy+j)
            y=patch(modal,56+(i*64+35)//70,(90 if tall else 62)+(j*64+35)//70)
            n,sx,sy=n+1,sx+x,sy+y
            xx,yy,xy=xx+x*x,yy+y*y,xy+x*y
    vx,vy,cov=n*xx-sx*sx,n*yy-sy*sy,n*xy-sx*sy
    return min(vx,vy)>n*n*100 and cov>0 and 100*cov*cov>=(81 if socket else 64)*vx*vy

def clear_footer(p):
    # Luminance of the exposed stone trim around the parked pointer.
    # Ignore its lower-right quadrant in cursor-inclusive offline captures.
    bands=[[43,42,41,42,43,44,45,42],[38,40,39,39,39,40,41,41],
           [51,54,58,54,60,58,56,55],[53,56,48,50,55,62,57,54],
           [63,57,56,57],[50,49,52,51],[42,36,41,45],[60,51,46,41]]
    for j,row in enumerate(bands):
        for i,expected in enumerate(row):
            total=0
            for y in range(j*8,j*8+8):
                for x in range(i*8,i*8+8):
                    v=p[y*64+x]
                    total+=v//65536+v//256%256+v%256
            if abs(total//192-expected)>8:
                return False
    return True

def close_state(data):
    inv=signature(data[4],64,8,120,[0,11,70,45,38,49,56,40],12)
    life=[0]*12
    for i,v in enumerate(data[5]):
        if min(v//65536,v//256%256,v%256)>155:
            life[(i%48)//4]+=1
    visible=all([abs(life[i]-n)<=9 for i,n in enumerate([0,21,31,52,24,22,4,34,37,38,26,27])])
    if header(data)=="SHOP":
        cross=[0]*5
        for i,v in enumerate(data[6]):
            if v//65536>190 and v//256%256>155 and v%256>75:
                cross[(i%20)//4]+=1
        if inv and not visible and clear_footer(data[7]) and all([abs(cross[i]-n)<=7 for i,n in enumerate([0,26,20,24,0])]):
            return "SHOP"
    elif visible:
        return "INVENTORY" if inv else "HUD"
    return "UNKNOWN"

def empty_editor_bag(rows):
    # Each dimmed slot needs both the dark grooves and the brighter texture.
    for row in rows:
        for x in [39,109,179,250,320,390,460,530,601,671,741,811]:
            dark,mid,total=0,0,0
            for y in range(0,8,2):
                for dx in range(-30,30,2):
                    v=row[y*848+x+dx]
                    r,g,b=v//65536,v//256%256,v%256
                    value=r+g+b
                    if value>72 or max(r,g,b)-min(r,g,b)>14:
                        return False
                    total+=value
                    if value<10:
                        dark+=1
                    if value>24:
                        mid+=1
            if dark<4 or dark>32 or mid<25 or mid>90 or total<18*120 or total>27*120:
                return False
    return True

def tall_number(r,p,button):
    length=number_length(p,button)
    if length=="UNKNOWN":
        return dict(r,state="UNKNOWN")
    digits=""
    labels={entry[0]:str(i) for i,entry in enumerate(DIGIT_PROFILES)}
    for i in range(int(length[-1])):
        # Rebase each complete 13px advance to the single-digit classifier.
        # number_length already checked intervening ink and terminal caret.
        glyph=[p[k+13*i] if 5<=k%60 and k%60<18 else 0 for k in range(1920)]
        key=field(glyph,button,tall=True)
        if key not in labels:
            return dict(r,state="UNKNOWN")
        digits+=labels[key]
    return dict(r,state=length,digits=digits)

def editor_result(r,p,button,number):
    # Only a dark, empty field with the disabled grey button may
    # be sampled again. It is not proof of keyboard focus.
    if number:
        return dict(r,state=number_length(p,button))
    grey=len([v for v in button if min(v//65536,v//256%256,v%256)>175 and abs(v//65536-v%256)<24])
    if grey>=650 and not any([v//256%256>60 for i,v in enumerate(p) if i%60!=5]):
        if all([v//256%256<=60 for v in p]):
            return dict(r,state="BLANK")
        return dict(r,state="CARET" if field(p,button)=="FOCUSED" else "UNKNOWN")
    return dict(r,state=field(p,button))

# Generated context classifiers by Tools/stash_sale/build.py.
def dark(pixels, x, y):
    n = 0
    for i in range((y-76)*96+x-396, (y-76)*96+x-375):
        if pixels[i]//65536 < 90:
            n += 1
    return n

def title(pixels):
    gold = 0
    for p in pixels[:192]:
        if p//65536 >= 190 and p//65536-p%256 >= 24:
            gold += 1
    if gold < 150:
        return "NONE"
    # 角色: horizontal strokes across the first character. 倉庫: bars in the second.
    if dark(pixels, 418, 90) >= 17 and dark(pixels, 418, 102) >= 17 and dark(pixels, 449, 105) < 7:
        return "CHARACTER"
    if dark(pixels, 418, 93) >= 13 and dark(pixels, 449, 94) >= 14 and dark(pixels, 449, 105) >= 17:
        return "STASH"
    return "UNKNOWN"

def hud_mode(orb):
    # Both layouts have red life on the left. Only the controller has
    # mana on the right of this same orb. Ignore the divider and rim.
    life, red, blue = 0, 0, 0
    for i, v in enumerate(orb):
        r, g, b = v//65536, v//256%256, v%256
        if r > max(g, b)+28:
            life += 1
            if i%152 >= 108:
                red += 1
        elif i%152 >= 108 and b > max(r, g)+25:
            blue += 1
    if life >= 520:
        if red >= 280:
            return "KEYBOARD"
        if blue >= 280:
            return "CONTROLLER"
    return "UNKNOWN"

CENTERS = [39, 109, 179, 250, 320, 390, 460, 530, 601, 671, 741, 811]

def rail(pixels):
    for y in range(12):
        hits = 0
        for x in CENTERS:
            red, blue, below = 0, 0, 0
            for dx in range(-25, 25, 2):
                i = y*848 + x + dx
                red += pixels[i] // 65536
                blue += pixels[i] % 256
                below += pixels[i+1696] // 65536
            if 55*25 < red and red < 175*25 and red - blue > 10*25 and below < 25*25:
                hits += 1
        if hits == 12:
            return True
    return False

# End context classifiers.

def context_panel(data):
    panel=title(data[8])
    if panel in ["STASH","CHARACTER"]:
        return panel,"KEYBOARD"
    mode=hud_mode(data[9]) if panel=="NONE" else "UNKNOWN"
    keyboard,controller=rail(data[10]),rail(data[11])
    if not keyboard and not controller:
        return ("HUD" if mode!="UNKNOWN" else "UNKNOWN"),mode
    bag="KEYBOARD" if keyboard else "CONTROLLER"
    if (keyboard and controller) or mode not in [bag,"UNKNOWN"]:
        return "UNKNOWN","UNKNOWN"
    return "INVENTORY",bag

def main(ctx):
    a = ctx.inputs
    boxes = [(292,132,72,32),(420,180,48,28),(408,80,72,28),(396,140,184,24)]
    if a["mode"]=="PAGE":
        r,data=read(boxes)
        return dict(r,state=header(data))
    if a["mode"]=="ROW":
        y=250+(a["row"]-1)*70
        for i in range(12):
            boxes.append((((60+70*i)//4)*4-28,(y+2)//4*4-28,56,56))
        r,data=read(boxes)
        if header(data)!="SHOP":
            return dict(r,state="UNKNOWN")
        cells=[cell(p) for p in data[4:]]
        return dict(r,state="SHOP",cells=["UNKNOWN" if c=="ICON" else c for c in cells])
    if a["mode"]=="EDITOR_BAG":
        r,data=read([(1692,y,848,8) for y in [816,888,956,1028,1096]])
        return dict(r,state="EMPTY" if empty_editor_bag(data) else "UNKNOWN")
    if a["mode"] in ["CLOSE","CONTEXT"]:
        boxes.extend([(2076,80,64,28),(64,1088,48,24),(828,80,20,20),(2136,1136,64,64)])
        if a["mode"]=="CONTEXT":
            boxes.extend([(396,76,96,32),(60,1300,152,8),(1692,1132,848,16),(1676,1220,848,16)])
        r,data=read(boxes)
        if a["mode"]=="CLOSE":
            return dict(r,state=close_state(data))
        panel,mode=context_panel(data)
        return dict(r,state=close_state(data),panel=panel,inputMode=mode)
    h = a["height"]
    if a["mode"] in ["QUICK_EDITOR","QUICK_NUMBER"]:
        y=((a["editorY"]+1)//3)*4 if h==4 else [864,872,904][h-1]
        band=32 if h==4 else 16
        r,data=read([(980,y-band,60,band*2),(1408,y-20,164,36),(420,180,48,28)])
        if not dimmed_tab(data[2]):
            return dict(r,state="UNKNOWN")
        pixels=data[0]
        if h==4:
            # Locate both input rules in native pixels before taking the glyph
            # window. The OCR crop centre alone is quantized to four rows.
            edges=[j for j in range(64) if len([v for v in pixels[j*60:(j+1)*60] if v//256%256>140])>=56]
            if len(edges)!=2 or edges[1]-edges[0]!=44:
                return dict(r,state="UNKNOWN")
            pixels=pixels[(edges[0]+8)*60:(edges[0]+40)*60]
            if a["mode"]=="QUICK_NUMBER":
                return tall_number(r,pixels,data[1])
        return editor_result(r,pixels,data[1],a["mode"]=="QUICK_NUMBER")
    if h>1 and a["column"]>11:
        return job.fail(code="MERCHANT_BOUNDS",message="Item exceeds grid")
    if a["mode"] in ["EDITOR","NUMBER"]:
        if a["row"]+h>13:
            return job.fail(code="MERCHANT_BOUNDS",message="Editor target exceeds grid")
        y=[864,872,904][h-1]
        cx,cy=23+70*a["column"]-(35 if h==1 else 0),215+70*(a["row"]-1)+35*h
        extent=176 if h==3 else 124
        left,top=cx//4*4-56,cy//4*4-(88 if h==3 else 60)
        r,data=read([(980,y-16,60,32),(1408,y-20,164,36),(420,180,48,28),
                     (left,top,112,extent),(1224,664 if h==3 else 692,112,extent)])
        if not dimmed_tab(data[2]) or not matching_icons(data[3],data[4],cx-left,cy-top,h):
            return dict(r,state="UNKNOWN")
        return editor_result(r,data[0],data[1],a["mode"]=="NUMBER")
    if a["mode"]=="FIELD":
        y = [864,872,904][h-1]
        r,data = read([(980,y-16,60,32),(1408,y-20,164,36)])
        return dict(r,state=field(data[0],data[1]))
    if a["row"]+h>13:
        return job.fail(code="MERCHANT_BOUNDS",message="Shop rectangle exceeds grid")
    for j in range(h):
        for i in range(1 if h==1 else 2):
            x,y = 58+(a["column"]-1+i)*70,250+(a["row"]-1+j)*70
            boxes.append(((x+2)//4*4-28,(y+2)//4*4-28,56,56))
    r,data = read(boxes)
    return dict(r,state=shop(data))
