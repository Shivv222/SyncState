import { setup } from 'xstate'
import { STEPS, type Step } from '../lib/types'

/**
 * The 5-step trip workflow: Tanker → Driver → Route → Review → Dispatch.
 *
 * The machine's current state is synchronized (workflow tier), so it can be
 * restored at the exact step on any device:
 *   - NEXT/BACK are user intents. NEXT is guarded by the shared Go engine
 *     (via `canMove`), and a taken transition emits a step.set op.
 *   - SYNC.<step> moves the machine to wherever the synced trip is, without
 *     emitting anything (another device moved it, or we just restored).
 */

type Events = { type: 'NEXT' } | { type: 'BACK' } | { type: `SYNC.${Step}` }

const syncTargets = Object.fromEntries(STEPS.map((s) => [`SYNC.${s}`, { target: `.${s}` }])) as Record<
  `SYNC.${Step}`,
  { target: string }
>

export const wizardMachine = setup({
  types: {
    context: {} as { tripId: string },
    input: {} as { tripId: string },
    events: {} as Events,
  },
  guards: {
    // Provided by the component: asks the WASM engine whether the move
    // would be accepted on the current view.
    canMove: (_, _params: { from: Step; to: Step }) => false,
  },
  actions: {
    commitStep: (_, _params: { from: Step; to: Step }) => {},
  },
}).createMachine({
  id: 'tripWizard',
  context: ({ input }) => ({ tripId: input.tripId }),
  initial: 'tanker',
  on: syncTargets,
  states: Object.fromEntries(
    STEPS.map((step, i) => {
      const on: Record<string, unknown> = {}
      const next = STEPS[i + 1]
      const prev = STEPS[i - 1]
      if (next) {
        const params = { from: step, to: next }
        on.NEXT = { guard: { type: 'canMove', params }, target: next, actions: { type: 'commitStep', params } }
      }
      if (prev) {
        const params = { from: step, to: prev }
        on.BACK = { guard: { type: 'canMove', params }, target: prev, actions: { type: 'commitStep', params } }
      }
      return [step, { on }]
    }),
  ) as never,
})
