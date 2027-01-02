import {markdownLanguage} from '@codemirror/lang-markdown'
import {front} from './properties.js'
import {formats,language} from './diagrams.js'

// Keep an index for every rendered code block, including read-only ones.
export function snippets(body){
  const offset=front(body).end, md=body.slice(offset), out=[]
  markdownLanguage.parser.parse(md).iterate({enter(cursor){
    if(cursor.name!=='CodeBlock' && cursor.name!=='FencedCode')return
    const node=cursor.node, index=out.push(null)-1
    if(node.parent?.name!=='Document'||node.name!=='FencedCode')return false
    const [a,b]=node.getChildren('CodeMark')
    if(!a||!b)return false
    const info=node.getChild('CodeInfo')
    const lang=info?md.slice(info.from,info.to).trim().split(/\s/)[0]:''
    if(formats.has(language(lang)))return false
    const from=md.indexOf('\n',a.to)+1, end=md.lastIndexOf('\n',b.from)+1
    if(!from||end<from)return false
    const code=md.slice(from,end).replace(/\r\n/g,'\n').replace(/\n$/,'')
    const nl=md[from-2]==='\r'?'\r\n':'\n'
    const fence=md.slice(a.from,a.to)
    out[index]={code,lang,replace(value){
      let width=fence.length
      for(const row of value.split('\n')){
        const t=row.trim()
        if(t.length>=width&&t===fence[0].repeat(t.length))width=t.length+1
      }
      const marker=fence[0].repeat(width)
      return body.slice(0,offset+a.from)+marker+md.slice(a.to,from)+
        (value?value.replace(/\r?\n/g,nl)+nl:'')+md.slice(end,b.from)+
        fence[0].repeat(Math.max(b.to-b.from,width))+md.slice(b.to)
    }}
    return false
  }})
  return out
}

export function editSnippets(root,p,changed){
  const nodes=[...root.querySelectorAll('pre > code')]
  if(!nodes.length)return
  const items=snippets(p.Body)
  if(nodes.length!==items.length)return
  nodes.forEach((code,i)=>{
    const item=items[i], pre=code.parentElement
    if(!item||item.code!==code.textContent.replace(/\r\n/g,'\n').replace(/\n$/,''))return
    pre.classList.add('wk-code')
    pre.tabIndex=0
    pre.title='Изменить код'
    pre.setAttribute('aria-label','Изменить код '+item.lang)
    function start(){
      if(pre.querySelector('textarea'))return
      const current=snippets(p.Body)[i]
      if(!current||current.code!==item.code)return
      const input=document.createElement('textarea')
      input.value=item.code
      input.spellcheck=false
      input.autocapitalize='off'
      input.setAttribute('aria-label',pre.getAttribute('aria-label'))
      input.wrap='off'
      const fit=()=>{input.rows=Math.min(22,Math.max(3,input.value.split('\n').length))}
      fit()
      input.oninput=()=>{
        fit()
        const block=snippets(p.Body)[i]
        if(!block||block.code!==item.code)return
        p.Body=block.replace(input.value)
        item.code=input.value
        changed()
      }
      input.onblur=()=>{
        code.textContent=item.code+'\n'
        pre.replaceChildren(code)
      }
      input.onkeydown=e=>{
        if(e.key==='Escape'||((e.metaKey||e.ctrlKey)&&e.key==='Enter')){
          e.preventDefault();e.stopPropagation();pre.focus()
        }
      }
      pre.replaceChildren(input)
      input.focus()
    }
    pre.onclick=()=>{if(!window.getSelection()?.toString())start()}
    pre.onkeydown=e=>{if(e.target===pre&&e.key==='Enter'){e.preventDefault();start()}}
  })
}
