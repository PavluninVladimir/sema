import {diagramBlock,diagramCard} from './diagrams.js'
import {StateField,StateEffect} from '@codemirror/state'
import {EditorView,Decoration,WidgetType} from '@codemirror/view'
import {ensureSyntaxTree,syntaxTree} from '@codemirror/language'
import {front} from './properties.js'
import {wikiImageURL,imagePageBytes,imagePageCount} from './wiki_images.js'

export const setMode=StateEffect.define()
export const mode=StateField.define({create:()=> 'live',update:(v,tr)=>tr.effects.find(e=>e.is(setMode))?.value??v})
class Diagram extends WidgetType {
  constructor(block){super();this.block=block}
  eq(other){return this.block.from===other.block.from&&this.block.kind===other.block.kind&&this.block.code===other.block.code}
  toDOM(view){
    const block=this.block
    return diagramCard(block.kind,block.code,()=>view.dom.dispatchEvent(new CustomEvent('wiki-edit-diagram',{detail:block,bubbles:true})))
  }
}
class WikiImage extends WidgetType {
  constructor(image,alt){super();this.image=image;this.alt=alt}
  eq(other){return this.image?.src===other.image?.src&&this.alt===other.alt}
  toDOM(){
    if(!this.image){const text=document.createElement('span');text.textContent=this.alt;return text}
    const image=document.createElement('img')
    image.className='wiki-inline-image'
    image.alt=this.alt
    image.width=this.image.width;image.height=this.image.height
    image.loading='lazy';image.decoding='async'
    image.src=this.image.src
    return image
  }
}
class Task extends WidgetType {
  constructor(done){super();this.done=done}
  eq(other){return this.done===other.done}
  toDOM(view){
    const box=document.createElement('input')
    box.type='checkbox'
    box.checked=this.done
    box.setAttribute('aria-label','Задача')
    box.onchange=()=>{
      const pos=view.posAtDOM(box)+1
      if(!/^\[[ xX]\]$/.test(view.state.sliceDoc(pos-1,pos+2)))return
      view.dispatch({changes:{from:pos,to:pos+1,insert:box.checked?'x':' '}})
    }
    return box
  }
}
export function decorate(state) {
  const ranges=[],doc=state.doc, display=state.field(mode), sel=state.selection.main
  let images=0, imageBytes=0
  const editing=(a,b)=>display==='live' && sel.from<=b && sel.to>=a
  const hide=(a,b)=>{if(a<b)ranges.push(Decoration.replace({}).range(a,b))}
  const mark=(a,b,cls)=>{if(a<b)ranges.push(Decoration.mark({class:'wk-'+cls}).range(a,b))}
  if(display==='source')return Decoration.none
  const end=front(doc.toString()).end
  if(end)hide(0,doc.lineAt(end-1).to)
  const tree=ensureSyntaxTree(state,doc.length,40) || syntaxTree(state)
  const styles={StrongEmphasis:'bold',Emphasis:'italic',Strikethrough:'strike',InlineCode:'inline',FencedCode:'block',Blockquote:'quotation'}
  tree.iterate({from:end,enter(n){
    const {from:a,to:b,name}=n
    if(a<end)return
    if(name==='Image'&&!editing(a,b)&&doc.lineAt(a).number===doc.lineAt(b-1).number){
      const url=n.node.getChild('URL'),marks=n.node.getChildren('LinkMark')
      const alt=marks.length>1?doc.sliceString(marks[0].to,marks[1].from):''
      const image=url&&images<imagePageCount?wikiImageURL(doc.sliceString(url.from,url.to),imagePageBytes-imageBytes):null
      if(image){images++;imageBytes+=image.size}
      ranges.push(Decoration.replace({widget:new WikiImage(image,alt)}).range(a,b))
      return false
    }
    if(name==='TaskMarker'){
      ranges.push(Decoration.replace({widget:new Task(doc.sliceString(a+1,b-1)!==' ')}).range(a,b))
      if(doc.sliceString(a+1,b-1)!==' ')mark(b,doc.lineAt(b).to,'strike')
      return false
    }
    if(name==='FencedCode'&&display!=='source'){
      const block=diagramBlock(n.node,(from,to)=>doc.sliceString(from,to))
      if(block&&(display==='read'||block.kind!=='mermaid')){
        ranges.push(Decoration.replace({widget:new Diagram(block),block:true}).range(a,b))
        return false
      }
    }
    if(styles[name])mark(a,b,styles[name])
    if(name==='FencedCode'||name==='CodeBlock')return false
    if(name.startsWith('ATXHeading'))mark(a,b,'h'+name.slice(-1))
    if(['HeaderMark','EmphasisMark','StrikethroughMark','CodeMark','QuoteMark'].includes(name)){
      const p=n.node.parent
      if(!editing(p.from,p.to))hide(a,b+Number(['HeaderMark','QuoteMark'].includes(name)&&doc.sliceString(b,b+1)===' '))
    }
  }})
  const re=/(?<!\\)(?:\[\[([^\]\n]+)\]\]|==([^=\n]+)==)/g
  for(const m of doc.toString().matchAll(re)){
    const a=m.index,b=a+m[0].length
    if(a<end)continue
    let n=tree.resolveInner(a,1)
    while(n && !['InlineCode','FencedCode','CodeBlock'].includes(n.name))n=n.parent
    if(n)continue
    mark(a,b,m[1]?'link':'highlight')
    if(!editing(a,b)){hide(a,a+2+(m[1]?m[1].lastIndexOf('|')+1:0));hide(b-2,b)}
  }
  return Decoration.set(ranges,true)
}
export const live=StateField.define({
 create:decorate,
 update:(v,tr)=>tr.docChanged||tr.selection||tr.effects.some(e=>e.is(setMode))||syntaxTree(tr.startState)!==syntaxTree(tr.state)?decorate(tr.state):v,
 provide:f=>[EditorView.decorations.from(f),EditorView.atomicRanges.of(v=>v.state.field(f).update({filter:(_a,_b,d)=>!d.spec.class}))]
})
