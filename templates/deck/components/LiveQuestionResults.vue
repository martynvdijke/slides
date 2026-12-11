<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { onSlideEnter, useIsSlideActive } from '@slidev/client'
import { useLiveRoom } from '../composables/useLiveRoom'

/**
 * Result slide for one deck question. The presenter lands here after the
 * question slide; the component reveals that question, then shows the correct
 * answer, the vote spread and a name → answer list sourced from the admin
 * answers endpoint. Polling keeps late answers visible.
 */
const props = withDefaults(defineProps<{
  question: string
  event?: string
  base?: string
  title?: string
}>(), {
  event: '',
  base: '',
  title: '',
})

const { event: liveEvent, configured, staticMode } = useLiveRoom({
  event: props.event,
  base: props.base,
})
const isActive = useIsSlideActive()

const question = ref<any>(null)
const answers = ref<any[]>([])
const error = ref('')
const loading = ref(true)
let timer: ReturnType<typeof setInterval> | null = null
let revealed = false
let inflight = false

const eventId = computed(() => liveEvent.value?.id ?? 0)
const prompt = computed(() => question.value?.prompt || 'Waiting for results…')
const kind = computed(() => question.value?.kind || '')
const total = computed(() => answers.value.length)

const correctLabel = computed(() => {
  const q = question.value
  if (!q || typeof q.correct_index !== 'number') return ''
  if (q.kind === 'yesno') return q.correct_index === 0 ? 'YES' : 'NO'
  return q.options?.[q.correct_index] ?? ''
})

function parseList(value: string): string[] | null {
  try {
    const parsed = JSON.parse(value)
    return Array.isArray(parsed) ? parsed.map(String) : null
  } catch {
    return null
  }
}

function gridLabel(value: string): string {
  try {
    const point = JSON.parse(value)
    if (typeof point.x !== 'number' || typeof point.y !== 'number') return value
    const idx = (point.y >= 0.5 ? 0 : 2) + (point.x >= 0.5 ? 1 : 0)
    return question.value?.options?.[idx] || `Quadrant ${idx + 1}`
  } catch {
    return value
  }
}

function formatAnswer(row: any): string {
  const q = question.value
  if (!q) return row.value
  if (q.kind === 'multi') return parseList(row.value)?.join(' + ') ?? row.value
  if (q.kind === 'ranking') {
    return parseList(row.value)?.map((item, i) => `${i + 1}. ${item}`).join(' → ') ?? row.value
  }
  if (q.kind === 'grid2x2') return gridLabel(row.value)
  if (q.kind === 'yesno') return String(row.value).toUpperCase()
  if (q.kind === 'nps') return `${row.value}/10`
  return row.value
}

function isCorrectRow(row: any): boolean {
  const q = question.value
  if (!q || typeof q.correct_index !== 'number' || !correctLabel.value) return false
  if (q.kind === 'poll') return row.value === correctLabel.value
  if (q.kind === 'yesno') return String(row.value).toLowerCase() === correctLabel.value.toLowerCase()
  if (q.kind === 'multi') {
    const picked = parseList(row.value) || []
    return picked.length === 1 && picked[0] === correctLabel.value
  }
  return false
}

function choiceLabels(): string[] {
  const q = question.value
  if (!q) return []
  if (q.kind === 'yesno') return ['YES', 'NO']
  if (q.kind === 'grid2x2') return q.options || []
  if (q.kind === 'poll' || q.kind === 'multi') return q.options || []
  return []
}

const counts = computed(() => {
  const q = question.value
  const labels = choiceLabels()
  if (!q || !labels.length) return []
  const tally = new Map<string, number>(labels.map((label) => [label, 0]))
  for (const row of answers.value) {
    if (q.kind === 'grid2x2') {
      const label = gridLabel(row.value)
      if (tally.has(label)) tally.set(label, (tally.get(label) || 0) + 1)
    } else if (q.kind === 'multi') {
      for (const picked of parseList(row.value) || []) {
        if (tally.has(picked)) tally.set(picked, (tally.get(picked) || 0) + 1)
      }
    } else if (q.kind === 'yesno') {
      const label = String(row.value).toUpperCase()
      if (tally.has(label)) tally.set(label, (tally.get(label) || 0) + 1)
    } else {
      if (tally.has(row.value)) tally.set(row.value, (tally.get(row.value) || 0) + 1)
    }
  }
  return labels.map((label, idx) => ({
    label,
    count: tally.get(label) || 0,
    correct: typeof q.correct_index === 'number' && idx === q.correct_index,
  }))
})

const people = computed(() => {
  return [...answers.value].sort((a, b) => String(a.name || '').localeCompare(String(b.name || '')))
})

const columns = computed(() => {
  const list = people.value
  const mid = Math.ceil(list.length / 2)
  return [list.slice(0, mid), list.slice(mid)]
})

async function readJSON(url: string): Promise<any> {
  const res = await fetch(url, { cache: 'no-store' })
  if (res.status === 401 || res.status === 403) {
    throw new Error('Sign in to the presenter panel to show names.')
  }
  if (!res.ok) throw new Error('Could not load results.')
  return res.json()
}

async function loadQuestions(): Promise<any[]> {
  const rows = await readJSON(`/api/admin/events/${eventId.value}/questions`)
  return Array.isArray(rows) ? rows : []
}

function findQuestion(rows: any[]): any {
  return rows.find((item) => item.slide_id === props.question || item.external_id === props.question)
}

async function load() {
  if (!isActive.value || !configured.value || !eventId.value || !props.question || inflight) return
  inflight = true
  try {
    let rows = await loadQuestions()
    let target = findQuestion(rows)
    if (!target) {
      error.value = 'Question not found for this deck.'
      return
    }
    if (!revealed) {
      revealed = true
      // Landing on the result slide ends the question: lock it and publish the
      // correct answer before rendering.
      await fetch(`/api/admin/events/${eventId.value}/questions/${target.id}/reveal`, { method: 'POST' }).catch(() => {})
      rows = await loadQuestions()
      target = findQuestion(rows) || target
    }
    question.value = target
    const answersRes = await fetch(
      `/api/admin/events/${eventId.value}/answers?question_id=${target.id}&status=visible`,
      { cache: 'no-store' },
    )
    if (answersRes.ok) {
      const body = await answersRes.json()
      answers.value = Array.isArray(body) ? body : []
    }
    error.value = ''
  } catch (e: any) {
    error.value = e?.message || 'Could not load results.'
  } finally {
    loading.value = false
    inflight = false
  }
}

watch(eventId, (id) => { if (id) void load() })
onSlideEnter(() => { void load() })

onMounted(() => {
  void load()
  timer = setInterval(() => { void load() }, 2000)
})

onUnmounted(() => {
  if (timer) clearInterval(timer)
  timer = null
})
</script>

<template>
  <div v-if="!staticMode && configured" class="lqr">
    <div class="lqr-head">
      <div class="lqr-kicker">{{ title || 'the room answered' }}</div>
      <h2 class="lqr-prompt">{{ prompt }}</h2>
    </div>

    <div v-if="correctLabel" class="lqr-correct">
      <span>correct answer</span>
      <strong>{{ correctLabel }}</strong>
    </div>

    <div v-if="counts.length" class="lqr-counts">
      <div
        v-for="item in counts"
        :key="item.label"
        class="lqr-count"
        :class="{ correct: item.correct }"
      >
        <b>{{ item.label }}</b>
        <span>{{ item.count }}</span>
      </div>
    </div>

    <div class="lqr-sub">
      <span>{{ total }} {{ total === 1 ? 'response' : 'responses' }}</span>
      <span v-if="correctLabel" class="lqr-sub-sep">·</span>
      <span v-if="correctLabel">check marks show correct answers</span>
    </div>

    <div v-if="error" class="lqr-note error">{{ error }}</div>
    <div v-else-if="loading && !people.length" class="lqr-note">Loading results…</div>
    <div v-else-if="!people.length" class="lqr-note">No answers yet.</div>

    <div v-else class="lqr-list">
      <div v-for="(column, ci) in columns" :key="ci" class="lqr-col">
        <div
          v-for="row in column"
          :key="row.id"
          class="lqr-row"
          :class="{ correct: isCorrectRow(row) }"
        >
          <span class="lqr-dot" :style="{ background: row.color || '#6366F1' }"></span>
          <span class="lqr-name">{{ row.name || 'Anonymous' }}</span>
          <span class="lqr-answer">{{ formatAnswer(row) }}</span>
          <span v-if="isCorrectRow(row)" class="lqr-tick">✓</span>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.lqr {
  width: 100%;
  max-width: 920px;
  margin: 0 auto;
  color: var(--text, #eceef2);
  text-align: left;
}

.lqr-head {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.lqr-kicker {
  font-family: var(--font-mono, monospace);
  font-size: 10px;
  letter-spacing: 0.18em;
  text-transform: uppercase;
  color: var(--accent, #5eead4);
}

.lqr-prompt {
  margin: 0;
  font-family: var(--font-display, "Space Grotesk", sans-serif);
  font-size: clamp(26px, 2.8vw, 44px);
  line-height: 1.15;
  letter-spacing: -0.035em;
}

.lqr-correct {
  display: inline-flex;
  align-items: baseline;
  gap: 10px;
  margin-top: 18px;
  padding: 9px 14px;
  border: 1px solid rgba(25, 178, 122, 0.35);
  border-radius: 10px;
  background: rgba(25, 178, 122, 0.09);
  font-family: var(--font-mono, monospace);
  font-size: 11px;
  letter-spacing: 0.12em;
  text-transform: uppercase;
  color: var(--muted, #9aa0b8);
}

.lqr-correct strong {
  font-family: var(--font-display, "Space Grotesk", sans-serif);
  font-size: 20px;
  letter-spacing: -0.02em;
  text-transform: none;
  color: #19b27a;
}

.lqr-counts {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 16px;
}

.lqr-count {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 7px 10px;
  border: 1px solid var(--border, #23252f);
  border-radius: 8px;
  background: var(--surface, #181b23);
  font-family: var(--font-mono, monospace);
  font-size: 11px;
  color: var(--muted, #9aa0b8);
}

.lqr-count b {
  font-weight: 500;
  color: var(--text, #eceef2);
}

.lqr-count span {
  padding: 1px 6px;
  border-radius: 5px;
  background: rgba(255, 255, 255, 0.06);
  font-variant-numeric: tabular-nums;
}

.lqr-count.correct {
  border-color: rgba(25, 178, 122, 0.4);
  background: rgba(25, 178, 122, 0.08);
}

.lqr-count.correct b {
  color: #19b27a;
}

.lqr-sub {
  display: flex;
  gap: 8px;
  margin-top: 10px;
  font-family: var(--font-mono, monospace);
  font-size: 10px;
  letter-spacing: 0.08em;
  text-transform: uppercase;
  color: var(--muted-2, #6f7484);
}

.lqr-note {
  margin-top: 26px;
  font-size: 14px;
  color: var(--muted, #9aa0b8);
}

.lqr-note.error {
  color: var(--warn, #e6a817);
}

.lqr-list {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 4px 26px;
  margin-top: 18px;
}

.lqr-col {
  min-width: 0;
}

.lqr-row {
  display: grid;
  grid-template-columns: 9px minmax(90px, 0.42fr) minmax(0, 1fr) 16px;
  align-items: center;
  gap: 8px;
  padding: 5px 7px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.045);
  font-size: 12.5px;
}

.lqr-row.correct {
  background: rgba(25, 178, 122, 0.055);
}

.lqr-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  opacity: 0.85;
}

.lqr-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
}

.lqr-answer {
  min-width: 0;
  color: var(--muted, #9aa0b8);
  overflow-wrap: anywhere;
}

.lqr-row.correct .lqr-answer {
  color: #19b27a;
}

.lqr-tick {
  font-size: 12px;
  color: #19b27a;
}

@media (max-width: 760px) {
  .lqr-list { grid-template-columns: 1fr; }
}
</style>
