import sys,glob,collections,json,os
sys.path.insert(0,'/home/user/Doubao/chats/38462235180429826/移植试验/mc26.1.2')
from nbt_read import load_region
from PIL import Image
WORLD='官方资源/服务端/world/dimensions/minecraft/overworld/region'
def decode_sec(sec):
    bs=sec.get('block_states',{}); pal=bs.get('palette',[]); data=bs.get('data')
    if not pal: return [],None
    names=[]
    for p in pal:
        props=p.get('Properties') or {}
        key=p.get('Name','minecraft:air').split(':')[-1]
        if props: key+='['+','.join(f'{k}={v}' for k,v in sorted(props.items()))+']'
        names.append(key)
    if len(pal)==1 or data is None: return names,[0]*4096
    bits=max(4,(len(pal)-1).bit_length()); per=64//bits; mask=(1<<bits)-1
    arr=[0]*4096
    for i in range(4096):
        v=(data[i//per]>>((i%per)*bits))&mask; arr[i]=v if v<len(pal) else 0
    return names,arr
chunks={}; st=collections.Counter(); full=0
for fn in glob.glob(WORLD+'/*.mca'):
    for (ix,iz),c in load_region(fn).items():
        s=c.get('Status'); st[s]+=1
        if s!='minecraft:full': continue
        cx,cz=c['xPos'],c['zPos']; full+=1
        secs=[]
        for sec in c.get('sections',[]):
            names,arr=decode_sec(sec)
            if names and arr is not None: secs.append((sec['Y'],names,arr))
        chunks[(cx,cz)]=(secs,c.get('sections',[]))
print('full chunks',full,'statuses',st)
# stats
heights={}; surface=collections.Counter(); water_cols=0; blocks=collections.Counter()
minx=maxx=minz=maxz=None
for (cx,cz),(secs,rawsecs) in chunks.items():
    for lx in range(16):
        for lz in range(16):
            wx,wz=cx*16+lx,cz*16+lz
            top=None; topname=None
            for sy,names,arr in sorted(secs,reverse=True):
                base=sy*16
                for ly in range(15,-1,-1):
                    idx=ly*256+lz*16+lx
                    n=names[arr[idx]]
                    if not n.startswith(('air','cave_air','void_air')):
                        top=base+ly; topname=n; break
                if top is not None: break
            if top is None: continue
            heights[(wx,wz)]=top; surface[topname.split('[')[0]]+=1
            if topname.startswith('water'): water_cols+=1
minx=min(k[0] for k in heights); maxx=max(k[0] for k in heights); minz=min(k[1] for k in heights); maxz=max(k[1] for k in heights)
print('bounds x',minx,maxx,'z',minz,maxz,'cols',len(heights),'heights',min(heights.values()),max(heights.values()))
print('surface top',surface.most_common(15))
# block counts across full chunks
for (cx,cz),(secs,rawsecs) in chunks.items():
    for sy,names,arr in secs:
        cnt=collections.Counter(arr)
        for pi,c in cnt.items():
            if names[pi].split('[')[0] not in ('air','cave_air','void_air'): blocks[names[pi].split('[')[0]]+=c
print('blocks',blocks.most_common(25))
# highest terrain columns
top10=sorted(heights.items(), key=lambda kv:-kv[1])[:10]
print('highest cols',top10)
# water sample: find large water regions and print center
water=[(x,z) for (x,z),y in heights.items() if False]
# determine water surface from blocks above? recompute water columns
wc=[]
for (cx,cz),(secs,rawsecs) in chunks.items():
    topsec=None
    for lx in range(0,16,4):
        for lz in range(0,16,4):
            pass
# map image: color by surface block, downsample to 1px per block
w=maxx-minx+1; h=maxz-minz+1
img=Image.new('RGB',(w,h),(0,0,0)); px=img.load()
colmap={'grass_block':(96,160,64),'dirt':(134,96,67),'podzol':(120,86,46),'coarse_dirt':(110,80,55),
 'water':(40,90,200),'sand':(220,210,150),'gravel':(140,135,135),'stone':(130,130,132),'snow':(245,250,255),
 'spruce_leaves':(36,82,50),'spruce_log':(92,66,40),'oak_leaves':(60,130,50),'short_grass':(100,170,70),
 'tall_grass':(90,155,65),'fern':(95,160,70),'large_fern':(95,160,70),'mud':(70,60,55),'clay':(155,160,170),
 'ice':(150,190,240),'moss_block':(90,130,60),'rooted_dirt':(120,95,70),'snow_block':(240,248,255)}
for (x,z),y in heights.items():
    # top block at column
    cx,cz=floor_div(x,16) if False else (x//16 if x>=0 else -((-x+15)//16)), (z//16 if z>=0 else -((-z+15)//16))
    secs,raw=chunks[(cx,cz)]; lx=x-cx*16; lz=z-cz*16; tn='?'
    done=False
    for sy,names,arr in sorted(secs,reverse=True):
        base=sy*16
        for ly in range(15,-1,-1):
            n=names[arr[ly*256+lz*16+lx]]
            if not n.startswith(('air','cave_air','void_air')):
                tn=n.split('[')[0]; done=True; break
        if done: break
    c=colmap.get(tn,(150,60,150))
    # shade by height
    sh=0.75+0.35*((y-55)/50.0); sh=max(0.5,min(1.25,sh))
    px[x-minx,z-minz]=(int(c[0]*sh),int(c[1]*sh),int(c[2]*sh))
img.save('/tmp/world_map.png'); print('map',w,h,'saved /tmp/world_map.png','origin',minx,minz)
# find good open meadow: high count of grass among radius 16
best=[]
for (x,z) in list(heights.keys())[::7]:
    if not (minx+24<=x<=maxx-24 and minz+24<=z<=maxz-24): continue
    score=0
    for dx in range(-12,13,3):
        for dz in range(-12,13,3):
            y=heights.get((x+dx,z+dz));
            if y is not None: score+=1
    if score>60: best.append((score,x,z,heights.get((x,z))))
print('open candidates',sorted(best,reverse=True)[:10])
json.dump({'bounds':[minx,maxx,minz,maxz],'heights':{f'{x},{z}':y for (x,z),y in heights.items()},'surface':surface.most_common(30)},open('/tmp/world_analysis.json','w'))
