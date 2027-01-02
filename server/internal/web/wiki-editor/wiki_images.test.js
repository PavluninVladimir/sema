import {test} from 'node:test'
import assert from 'node:assert/strict'
import {EditorState} from '@codemirror/state'
import {markdown,markdownLanguage} from '@codemirror/lang-markdown'
import {decorate,mode,setMode} from './live.js'
import {wikiImageURL} from './wiki_images.js'

const png='data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/r9sAAAAASUVORK5CYII='
const jpeg='data:image/jpeg;base64,'+Buffer.from([255,216,255,192,0,11,8,0,3,0,2,1,1,0x11,0,255,217]).toString('base64')

test('Поддерживаются только локальные JPEG и PNG допустимого размера',()=>{
 assert.deepEqual(wikiImageURL(png),{src:png,width:1,height:1,size:68})
 assert.equal(wikiImageURL(jpeg).width,2)
 assert.equal(wikiImageURL(jpeg).height,3)
 for(const url of [
   'https://example.invalid/track',
   'data:image/svg+xml;base64,AAAA',
   png.replace('image/png','image/jpeg'),
   png.slice(0,-1),
   'data:image/png;base64,'+'AAAA'.repeat(700000),
 ])assert.equal(wikiImageURL(url),null)
 const data=Buffer.from(png.split(',')[1],'base64')
 data.writeUInt32BE(8193,16)
 assert.equal(wikiImageURL('data:image/png;base64,'+data.toString('base64')),null)
 assert.equal(wikiImageURL(png,67),null)
})

test('У отдельной строки картинки в режиме чтения есть безопасный виджет без правки Markdown',()=>{
 const body='![Снимок]('+png+')\n![Другой]('+jpeg+')\n![Снаружи](https://example.invalid/pixel)'
 const state=EditorState.create({doc:body,extensions:[markdown({base:markdownLanguage}),mode]})
 const read=state.update({effects:setMode.of('read')}).state
 const found=[]
 decorate(read).between(0,body.length,(_from,_to,deco)=>{
   const widget=deco.spec.widget
   if(widget?.alt)found.push([widget.alt,widget.image?.src??null])
 })
 assert.deepEqual(found,[['Снимок',png],['Другой',jpeg],['Снаружи',null]])
 assert.equal(read.doc.toString(),body)
})
