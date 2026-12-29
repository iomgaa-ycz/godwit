import { Plus, X } from 'lucide-react'
import { useRef, type KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '../../components/ui/button'
import { Field, Input } from '../../components/ui/field'
import { tagProblem } from '../../data/views/form'
import { TagChip } from './bits'
import { NS } from './i18n'

const COMMA = /[,，]/

/**
 * The source tags of an account as chips with one box after them. What stands
 * in the box is the form's to keep: a tag that cannot join stays there with the
 * reason, and the form does not save past it. A template account takes none.
 */
export function TagEditor({
  id,
  tags,
  draft,
  template,
  disabled,
  error,
  onChange,
  onDraft,
}: {
  id: string
  tags: readonly string[]
  draft: string
  template: boolean
  disabled: boolean
  error?: string
  onChange: (tags: string[]) => void
  onDraft: (draft: string) => void
}) {
  const { t } = useTranslation(NS)
  const box = useRef<HTMLInputElement | null>(null)

  /** Puts every tag of `text` that may join on the list and leaves the first that may not in the box. */
  const take = (text: string): void => {
    const next = [...tags]
    let left = ''
    for (const part of text.split(COMMA).map((p) => p.trim())) {
      if (part === '') continue
      if (left === '' && tagProblem(part, next) === null) next.push(part)
      else left = left === '' ? part : `${left},${part}`
    }
    if (next.length > tags.length) onChange(next)
    onDraft(left)
  }
  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>): void => {
    if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
      e.preventDefault()
      take(draft)
    } else if (e.key === 'Backspace' && draft === '' && tags.length > 0) onChange(tags.slice(0, -1))
  }
  const typed = draft.trim()
  const wrong = typed === '' ? null : tagProblem(typed, tags)
  const said = error ?? (wrong === null ? undefined : t(`form.v.${wrong}`))

  return (
    <Field label={t('sourceTags.label')} htmlFor={id} hint={t(template ? 'form.tagsTemplate' : 'form.tagsHint')} error={template ? undefined : said}>
      {tags.length > 0 ? (
        <span className="acct-tags">
          {tags.map((tag) => (
            <TagChip
              key={tag}
              tag={tag}
              action={
                template ? null : (
                  <button
                    type="button"
                    className="acct-tag__x"
                    aria-label={t('form.tagRemove', { tag })}
                    disabled={disabled}
                    onClick={() => {
                      onChange(tags.filter((x) => x !== tag))
                      box.current?.focus()
                    }}
                  >
                    <X size={12} strokeWidth={2} aria-hidden="true" />
                  </button>
                )
              }
            />
          ))}
        </span>
      ) : null}
      <span className="acct-tagbox">
        <Input
          ref={box}
          id={id}
          className="mono"
          value={template ? '' : draft}
          disabled={disabled || template}
          invalid={!template && said !== undefined}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          onChange={(e) => (COMMA.test(e.target.value) ? take(e.target.value) : onDraft(e.target.value))}
          onKeyDown={onKeyDown}
          onBlur={() => take(draft)}
        />
        <Button variant="secondary" size="sm" disabled={disabled || template || typed === '' || wrong !== null} onClick={() => take(draft)}>
          <Plus size={14} strokeWidth={2} aria-hidden="true" />
          {t('form.tagAdd')}
        </Button>
      </span>
    </Field>
  )
}
