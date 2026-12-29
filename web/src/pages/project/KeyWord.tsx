import { useTeamKeys } from '../../data'
import { monoClass } from '../../lib/mono'
import { KEYS_GATE, useGate } from '../../runtime'

/** A key by the name it was given; one of the configuration file, or one whose name the reader may not ask for, has only its ID. */
export function KeyWord({ id }: { id: string }) {
  const keys = useTeamKeys({}, { enabled: useGate(KEYS_GATE) })
  const name = keys.data?.keys.find((k) => k.id === id)?.name ?? id
  return (
    <span className={monoClass(name)} title={name === id ? undefined : `${name} · ${id}`}>
      {name}
    </span>
  )
}
