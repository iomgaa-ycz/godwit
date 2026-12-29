import { useTeamKeys } from '../../data'
import { monoClass } from '../../lib/mono'
import { KEYS_GATE, useGate } from '../../runtime'

export function KeyWord({ id }: { id: string }) {
  const keys = useTeamKeys({}, { enabled: useGate(KEYS_GATE) })
  const name = keys.data?.keys.find((k) => k.id === id)?.name ?? id
  return (
    <span className={monoClass(name)} title={name === id ? undefined : `${name} · ${id}`}>
      {name}
    </span>
  )
}
