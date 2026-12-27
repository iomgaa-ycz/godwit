import { setLang } from '../../i18n'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, test } from 'vitest'
import { ProcessTags } from './Process'

afterEach(() => {
  cleanup()
  setLang('zh-CN')
})

type Call = Parameters<typeof ProcessTags>[0]['call']
const call = (attempts: number, switches = 0, queued_ms = 0, waited_ms = 0): Call => ({ attempts, switches, queued_ms, waited_ms })
const tags = (c: Call): string[] => {
  const { container, unmount } = render(<ProcessTags call={c} none="none" />)
  const said = [...container.querySelectorAll('.proc > span')].map((el) => el.textContent ?? '')
  unmount()
  return said
}

test('a call that went straight through has no tag, and the table says so in its own way', () => {
  expect(render(<ProcessTags call={call(1)} none={<i>—</i>} />).container.innerHTML).toBe('<i>—</i>')
  expect(render(<ProcessTags call={call(0)} />).container.innerHTML).toBe('')
})

test('two tags at most say what the gateway did, the longest wait before the shorter one, and the rest is counted', () => {
  expect(tags(call(4, 3, 4_180, 974_350))).toEqual(['换号×3', '等上游 16m', '+1'])
  expect(tags(call(3, 1, 4_180, 226_400))).toEqual(['换号×1', '等上游 3.8m', '+2'])
  expect(tags(call(3, 0, 41_000))).toEqual(['重试×2', '排队 41s'])
  expect(tags(call(5, 2))).toEqual(['换号×2', '重试×2'])
  expect(tags(call(1, 0, 90_000, 4_000))).toEqual(['排队 1.5m', '等上游 4s'])
  expect(tags(call(1, 0, 340))).toEqual(['排队 340ms'])
})

test('the tags in English count in the singular and the plural', () => {
  act(() => setLang('en'))
  expect(tags(call(4, 3, 4_180))).toEqual(['3 switches', 'Q 4.2s'])
  expect(tags(call(2, 1, 0, 974_350))).toEqual(['1 switch', 'Wait 16m'])
  expect([tags(call(2)), tags(call(3))].flat()).toEqual(['1 retry', '2 retries'])
})

test('a press on the tags gives every figure exact and says what the waits were for', () => {
  render(<ProcessTags call={call(5, 3, 4_180, 974_350)} />)
  fireEvent.click(screen.getByRole('button', { name: '换号×3等上游 16m+2' }))
  const card = screen.getByRole('dialog')
  expect([...card.querySelectorAll('.ulines__row')].map((el) => [...el.children].map((x) => x.textContent))).toEqual([['尝试', '5 次'], ['换账号', '3 次'], ['重试（没换账号）', '1 次'], ['排队', '4.2 秒'], ['等上游', '16 分 14 秒']])
  expect([...card.querySelectorAll('.ulines__note')].map((el) => el.textContent)).toEqual(['排队：等账号、请求速率或项目并发空出位置', '等上游：等账号的冷却过去，或额度恢复'])
})

test('the card holds only what happened', () => {
  render(<ProcessTags call={call(2, 1)} />)
  fireEvent.click(screen.getByRole('button'))
  expect(screen.getByRole('dialog').textContent).toBe('尝试2 次换账号1 次')
})
