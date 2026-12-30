import {markdownLanguage} from '@codemirror/lang-markdown'
import {front} from './properties.js'

export function taskPositions(body) {
  const offset = front(body).end
  const positions = []
  markdownLanguage.parser.parse(body.slice(offset)).iterate({
    enter(node) {
      if (node.name === 'TaskMarker') positions.push(offset + node.from + 1)
    }
  })
  return positions
}

export function wordCount(body) {
  return (body.slice(front(body).end).match(/\S+/gu) || []).length
}
