// Один узел на идентификатор. Обратные связи идут под графом.
export function layout({nodes,edges}){
 const levels=new Map(),queue=[],counts=[]
 for(const key of nodes.keys())if(!edges.some(([,to])=>to===key))queue.push([key,0])
 while(levels.size<nodes.size){
   if(!queue.length)queue.push([[...nodes.keys()].find(id=>!levels.has(id)),0])
   const [id,level]=queue.shift()
   if(levels.has(id))continue
   levels.set(id,level)
   counts[level]=(counts[level]||0)+1
   for(const [a,b] of edges)if(a===id)queue.push([b,level+1])
 }
 const points=new Map(),seen=[],rows=Math.max(...counts)
 for(const id of nodes.keys()){
   const col=levels.get(id),row=seen[col]||0
   points.set(id,[92+col*204,52+((rows-counts[col])/2+row)*104])
   seen[col]=row+1
 }
 return {points,width:204*counts.length,height:104*rows+36}
}
function svg(tag,attrs={},text){
 const el=document.createElementNS('http://www.w3.org/2000/svg',tag)
 for(const [name,value] of Object.entries(attrs))el.setAttribute(name,String(value))
 if(text)el.textContent=text
 return el
}
export function draw(chart,graph){
 const {nodes,edges,shapes}=graph
 const {points,width,height}=layout(graph)
 const board=svg('svg',{viewBox:[0,0,width,height].join(' '),role:'img','aria-label':[...nodes.values(),...edges.map(([a,b,label])=>[nodes.get(a),label,'→',nodes.get(b)].join(' '))].join('; ')})
 const label=(x,y,s,size=13)=>svg('text',{x,y,'text-anchor':'middle','font-size':size,fill:'currentColor'},s)
 const clip=(s,n)=>[...s].length>n?[...s].slice(0,n-1).join('')+'…':s
 for(const [a,b,caption] of edges){
   const [x,y]=points.get(a),[tx,ty]=points.get(b)
   const start=x+68,end=tx-68,mid=(tx+x)/2,base=height-15
   const turns=x<tx?['H',mid,'V',ty]:['H',start+16,'V',base,'H',end-16,'V',ty]
   const path=svg('path',{d:['M',start,y,...turns,'H',end,'m',-7,-4,'l',7,4,-7,4].join(' '),stroke:'currentColor','stroke-width':1.6,opacity:0.65,fill:'none'})
   board.append(path)
   if(caption){
     const l=label(x<tx?tx-101:mid,x<tx?ty-10:base-4,clip(caption,8),12)
     l.append(svg('title',{},caption))
     board.append(l)
   }
 }
 for(const [id,title] of nodes){
   const [x,y]=points.get(id),shape=shapes.get(id)
   const node=svg('g',{class:'wk-graph-'+(shape||'action')})
   node.append(svg('title',{},title),svg('rect',{x:x-68,y:y-28,width:136,height:56,rx:shape==='event'?28:10,fill:'currentColor','fill-opacity':0.08,stroke:'currentColor','stroke-opacity':0.72}))
   const name=clip((shape==='gate'?'◇ ':'')+title,32)
   if([...name].length>16){
     node.append(label(x,y-3,[...name].slice(0,16).join('')),label(x,y+14,[...name].slice(16).join('')))
   }else node.append(label(x,y+5,name))
   board.append(node)
 }
 const toolbar=document.createElement('div')
 toolbar.className='wk-graph-tools'
 let scale=100
 function zoom(delta){
   scale=delta?Math.max(50,Math.min(scale+delta,180)):100
   board.setAttribute('width',width*scale/100)
   board.setAttribute('height',height*scale/100)
   toolbar.children[1].textContent=scale+' %'
 }
 for(const [icon,title,delta] of [['−','Уменьшить',-10],['','Исходный размер',0],['+','Увеличить',10]]){
   const b=document.createElement('button')
   b.className='wk-button';b.type='button';b.textContent=icon;b.title=title
   b.setAttribute('aria-label',title);b.onclick=()=>zoom(delta)
   toolbar.append(b)
 }
 zoom(0)
 const viewport=document.createElement('div')
 viewport.className='wk-graph-viewport';viewport.tabIndex=0
 viewport.append(board)
 chart.replaceChildren(viewport,toolbar)
}
