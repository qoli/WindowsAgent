# Relative geometry is anchored to the heading, not to the tooltip bottom.
def ink(v):
    return v//65536>145 and v//256%256>145 and v%256>70

def profile(p,x,y,w,h):
    return [len([i for i in range(x,x+w) if ink(p[j*208+i])]) for j in range(y,y+h)]

def matches(line,start,expected):
    return all([abs(line[start+i]-v)<=10 for i,v in enumerate(expected)])

def strokes(p,x,y,spans):
    # Require both ink and negative space across each complete row.
    errors=0
    for j,row in enumerate(spans):
        for i in range(12):
            on=False
            for left,right in row:
                if left<=i and i<=right:
                    on=True
            if ink(p[(y+j)*208+x+i])!=on:
                errors+=1
    return errors

def classify(p,cx,cy):
    # Vertical ink projections include all four heading and three currency
    # characters. Allow a few pixels of OCR centre error.
    line=profile(p,cx-58,cy-17,116,35)
    offsets=[i for i in range(13) if matches(line,i,[12,32,33,25,66,75,33,34,52,29,41,50,38,43,42,50,46,35,38,24,35,41,23])]
    if len(offsets)!=1:
        return "UNKNOWN","HEADING"
    y=cy+offsets[0]-6
    if not matches(profile(p,cx-4,y+34,88,23),0,[6,10,51,64,26,7,19,29,28,22,39,35,40,28,32,44,24,18,25,42,33,24,13]):
        return "UNKNOWN","CURRENCY"
    # Find the leading ink of the number. Extra digits, prefixes and
    # partial rows do not qualify as a one-digit field.
    cols=[i for i in range(cx-96,cx-61) if any([ink(p[j*208+i]) for j in range(y+31,y+60)])]
    if not cols or abs(cols[0]-(cx-71))>4:
        return "UNKNOWN","MARGIN"
    x=cols[0]
    if any([ink(p[j*208+i]) for j in [y+33,y+34,y+56,y+57] for i in range(x,x+24)]):
        return "UNKNOWN","MARGIN"
    # One has a tall central stem. Two has an open descending diagonal.
    # Three has two open bowls. Require a separate crossed suffix.
    one=[[],[(2,6)],[(1,6)],[(1,6)]]+[[(4,6)]]*13+[[(0,9)]]*2
    two=[[(3,7)],[(1,8)],[(0,3),(5,9)],[(0,1),(8,10)]]+[[(8,10)]]*4+[[(8,9)],[(7,9)],[(7,9)],[(6,8)],[(5,7)],[(4,6)],[(3,5)],[(2,5)],[(1,4)]]+[[(0,11)]]*2
    three=[[(3,7)],[(1,9)],[(0,4),(6,9)],[(1,2),(8,10)]]+[[(8,10)]]*3+[
        [(7,9)],[(4,8)],[(3,7)],[(4,9)],[(8,10)],[(9,10)]]+[[(9,11)]]*3+[
        [(0,2),(8,10)],[(0,9)],[(2,8)]]
    cross=[[(1,2),(9,11)],[(1,3),(9,10)],[(2,4),(8,10)],[(2,4),(7,9)],[(3,5),(7,8)],[(4,8)],[(4,7)]]
    cross=cross+cross[::-1]
    found=[]
    for name,shape,shift in [("ONE",one,12),("TWO",two,13),("THREE",three,13)]:
        if (strokes(p,x,y+36,shape)<=12 and strokes(p,x+shift,y+41,cross)<=12 and
            not any([ink(p[j*208+i]) for i in range(x+shift,x+shift+12) for j in range(y+35,y+40)])):
            found.append(name)
    if len(found)!=1:
        return "UNKNOWN","GLYPH"
    return found[0],"MATCH"

def main(ctx):
    a=ctx.inputs
    x,y=a["headingX"],a["headingY"]
    l,t=x//4*4-104,y//4*4-20
    r=observer.screen.read_regions(regions=[dict(x=l*3//4,y=t*3//4,w=156,h=69)],sampling="native")
    f=r["frame"]
    fg=f["foreground"]
    if (fg["processId"]!=a["expectedProcessId"] or fg["executableName"].lower()!="pathofexilesteam.exe" or
        (f["width"],f["height"])!=(2560,1440) or r["sampling"]!="native" or len(r["regions"])!=1):
        return job.fail(code="ASK_FRAME",message="Unexpected tooltip frame")
    b,m=r["regions"][0]["physicalRegion"],r["regions"][0]["image"]
    if ((b["left"],b["top"],b["width"],b["height"])!=(l,t,208,92) or
        (m["width"],m["height"])!=(208,92) or m["encoding"]!="rgb24-packed" or len(m["pixels"])!=208*92):
        return job.fail(code="ASK_REGION",message="Invalid native price crop")
    state,reason=classify(m["pixels"],x-l,y-t)
    return dict(processId=fg["processId"],capturedAt=f["capturedAt"],source="resident-wgc",state=state,reason=reason)
