export function parseXML(code){
 if(/<!DOCTYPE|<!ENTITY/i.test(code))throw Error()
 const doc=new DOMParser().parseFromString(code,'application/xml')
 if(doc.querySelector('parsererror'))throw Error()
 return doc
}
export async function expand(raw){
 const data=Uint8Array.from(atob(raw.trim()),c=>c.charCodeAt(0))
 const stream=new Blob([data]).stream().pipeThrough(new DecompressionStream('deflate-raw'))
 let text='',size=0
 const decoder=new TextDecoder('utf-8',{fatal:true})
 for await(const part of stream){
   size+=part.length
   if(size>1048576)throw Error()
   text+=decoder.decode(part,{stream:true})
 }
 return decodeURIComponent(text+decoder.decode())
}


const attr=(node,key)=>node?.getAttribute(key)
const n=(node,key,fallback=0)=>{
 const raw=attr(node,key),v=raw===null||raw===undefined?fallback:Number(raw)
 if(!Number.isFinite(v)||Math.abs(v)>20000)throw Error('Геометрия старой схемы выходит за границы холста.')
 return v
}
const style=(node,key)=>attr(node,'style')?.split(';').find(v=>v.startsWith(key+'='))?.slice(key.length+1)
const label=node=>String(attr(node.parentElement,'label')??attr(node,'value')??'').replace(/<[^<>]*>/g,' ').replace(/\s+/g,' ').trim().slice(0,500)
const cellId=node=>attr(node,'id')??attr(node.parentElement,'id')
const finitePoint=point=>point.every(v=>Number.isFinite(v)&&Math.abs(v)<=24000)
const fail=()=>{throw Error('Нет встроенного просмотра для этого исходного XML.')}

export async function legacySema(raw){
 if(raw.length>524288)fail()
 const document=parseXML(raw),outer=document.documentElement
 let model=outer
 if(outer.localName==='mxfile'){
   const sheets=Array.from(outer.children).filter(node=>node.localName==='diagram')
   if(sheets.length!==1)fail()
   const sheet=sheets[0]
   model=sheet.firstElementChild
   if(!model){const body=sheet.textContent.trim();model=parseXML(body.startsWith('<')?body:await expand(body)).documentElement}
 }
 if(model?.localName!=='mxGraphModel')fail()
 const cells=Array.from(model.getElementsByTagName('mxCell'))
 if(cells.length>1200)fail()
 const blocks=[],links=[],geometry=new Map(),vertices=new Map(),seen=new Set()
 cells.forEach(cell=>{
   const id=cellId(cell)
   if(!id||seen.has(id))fail()
   seen.add(id)
   if(attr(cell,'vertex')==='1')vertices.set(id,cell)
 })
 function box(id,chain=new Set()){
   if(geometry.has(id))return geometry.get(id)
   if(chain.has(id)||chain.size>64)fail()
   const cell=vertices.get(id),geo=cell&&Array.from(cell.children).find(child=>child.localName==='mxGeometry')
   if(!geo)fail()
   chain.add(id)
   const far=attr(cell,'parent'),p=vertices.has(far)?box(far,chain):null
   const rel=attr(geo,'relative')==='1'
   const x=(p?.x??0)+n(geo,'x')*(p&&rel?p.width:1),y=(p?.y??0)+n(geo,'y')*(p&&rel?p.height:1)
   const width=Math.max(n(geo,'width',1),1),height=Math.max(n(geo,'height',1),1)
   if(!finitePoint([x,y])||!finitePoint([x+width,y+height]))fail()
   const rawShape=style(cell,'shape')??attr(cell,'style')?.split(';')[0]
   const shape=({umlLifeline:'lifeline',umlFrame:'frame',ellipse:'oval',rhombus:'diamond',text:'text',line:'line'})[rawShape]??'rectangle'
   const header=Number(style(cell,'size'))
   const result={id,text:label(cell),x,y,width,height,shape,header:Number.isFinite(header)&&header>0?header:48,
     mirror:style(cell,'lifelineMirror')==='1',dashed:style(cell,'dashed')==='1'}
   geometry.set(id,result);return result
 }
 function center(v){return [v.x+v.width/2,v.y+v.height/2]}
 function boundary(v,towards){
   const [x,y]=center(v),dx=towards[0]-x,dy=towards[1]-y
   const scale=Math.max(Math.abs(dx*2/v.width),Math.abs(dy*2/v.height))||1
   return [x+dx/scale,y+dy/scale]
 }
 cells.forEach((cell,order)=>{
   const id=cellId(cell)
   if(vertices.has(id)){blocks.push({...box(id),order});return}
   if(attr(cell,'edge')!=='1')return
   const geo=Array.from(cell.children).find(child=>child.localName==='mxGeometry')
   if(!geo)fail()
   const oldFrom=attr(cell,'source'),oldTo=attr(cell,'target'),parent=attr(cell,'parent')
   const a=vertices.has(oldFrom)?box(oldFrom):null,b=vertices.has(oldTo)?box(oldTo):null,p=vertices.has(parent)?box(parent):null
   const point=node=>[n(node,'x')+(p?.x??0),n(node,'y')+(p?.y??0)]
   const explicit=name=>{
     const node=Array.from(geo.children).find(el=>el.localName==='mxPoint'&&attr(el,'as')===name)
     return node?point(node):null
   }
   const waypoints=Array.from(geo.children).find(el=>el.localName==='Array'&&attr(el,'as')==='points')
   const points=Array.from(waypoints?.children??[]).filter(el=>el.localName==='mxPoint').map(point)
   const first=explicit('sourcePoint'),last=explicit('targetPoint')
   const aim=points[0]??last??(b&&center(b))
   const start=first??(a&&aim&&boundary(a,aim)),end=last??(b&&start&&boundary(b,points.at(-1)??start))
   if(!start||!end)fail()
   let route=[start,...points,end]
   if(!points.length&&start[0]===end[0]&&start[1]===end[1]&&a){
     const {x,y,width,height}=a
     route=[[x+width,y+height/2],[x+width+30,y+height/2],[x+width+30,y-25],[x+width/2,y-25],[x+width/2,y]]
   }
   if(route.length>128||!route.every(finitePoint))fail()
   links.push({id,text:label(cell),points:route,arrow:style(cell,'endArrow')!=='none',dashed:style(cell,'dashed')==='1',order})
 })
 if(!blocks.length&&!links.length)fail()
 return {blocks,links}
}
