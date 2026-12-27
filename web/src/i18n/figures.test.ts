import i18n from 'i18next'
import { expect, test } from 'vitest'
import './index'

// A page or a block registers its own texts when its messages are imported.
const registered = import.meta.glob(['../pages/*/i18n*.ts', '../components/*/i18n*.ts'], { eager: true })

const texts = (v: unknown): string[] => (typeof v === 'string' ? [v] : typeof v === 'object' && v !== null ? Object.values(v).flatMap(texts) : [])

/** Ways of telling the reader to doubt what the console itself shows. "可能" and "may" stay where something really is open: a write the gateway did not confirm, a call or an account it cannot find. */
const DOUBTS = {
  'zh-CN': /可能(少|漏|多|偏|不)|不完全一致|仅供参考|未必|自行检查|数字只含|(记录|名单|样本|数据)[^，。；]{0,4}不(全|完整)/,
  en: /\bmay (be (too low|incomplete|missing|inaccurate)|not (agree|match|add up))|for reference only|check it before you share|(record|list|data|sample) (is|may be) incomplete/i,
}

test.each(['zh-CN', 'en'] as const)('no %s text tells the reader to doubt the figures beside it', (lng) => {
  expect(Object.keys(registered).length).toBeGreaterThan(8)
  const said = texts(i18n.getDataByLanguage(lng))
  expect(said.length).toBeGreaterThan(1_000)
  expect(said.filter((s) => DOUBTS[lng].test(s))).toEqual([])
})

test('the words that are looked for are the ones that were there', () => {
  for (const s of ['可能少计', '记录可能不完整', '账本里有些记录不全，可能漏掉几件', '数字可能不完全一致', '分享前请自行检查', '名单不全：有鉴权插件没有给出 key 名单']) expect(s).toMatch(DOUBTS['zh-CN'])
  for (const s of ['may be too low', 'The record may be incomplete', 'a few events may be missing', 'the numbers may not agree exactly', 'Check it before you share it.', ' (the list is incomplete)']) expect(s).toMatch(DOUBTS.en)
  for (const s of ['找不到这个账号，可能已被删除。', '上游的回答不完整', '可能已经恢复，先核实再决定是否重试']) expect(s).not.toMatch(DOUBTS['zh-CN'])
})
