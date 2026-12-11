import { test, expect } from '@playwright/test'
import { enterAudience, login } from './helpers'

/**
 * The homelab deck has no baked VITE_EVENT_CODE; it reads the event from its
 * own questions.json, which the server also uses to seed the "homelab" event.
 * Loaded with no query params it must therefore show a real join card, and
 * landing on a question slide must auto-activate that question for the room.
 */
test.describe('homelab deck seeded defaults', () => {
  test('connects to the seeded homelab event with no query params', async ({ page, request }) => {
    const errors: string[] = []
    const ignored = [/Wake Lock permission request denied/i]
    page.on('pageerror', (e) => {
      if (!ignored.some((re) => re.test(e.message))) errors.push(e.message)
    })

    await page.goto('/homelab/')
    await expect(page).toHaveTitle(/Deathstar/i)

    const join = page.locator('.live-join').first()
    await expect(join).toBeAttached()
    await expect(join.locator('.live-join-qr img')).toBeAttached()
    await expect(join.locator('.live-join-setup')).toHaveCount(0)
    await expect(page.getByText(/not configured/i)).toHaveCount(0)

    const room = (await join.locator('.live-join-room').first().textContent())?.trim() ?? ''
    expect(room).toMatch(/^[A-Z0-9]{5}$/)
    const resolved = await request.get(`/api/join/${room}`)
    expect(resolved.ok()).toBeTruthy()
    expect((await resolved.json()).code).toBe('homelab')

    expect(errors, `page errors: ${errors.join('; ')}`).toEqual([])
  })

  test('landing on a question slide auto-activates it for the audience', async ({ page, request }) => {
    // Authenticate the browser context: the presenter panel only broadcasts
    // slide changes while signed in, matching how the deck is presented.
    await login(page.context().request)

    const activePrompt = async (): Promise<string> => {
      const res = await page.context().request.get('/api/events/homelab/state')
      expect(res.ok()).toBeTruthy()
      const body = await res.json()
      return body.active_question?.prompt ?? ''
    }

    // Slide numbers shift whenever the deck is edited, so read them from the
    // same manifest the deck itself uses.
    const manifestRes = await request.get('/homelab/questions.json')
    expect(manifestRes.ok()).toBeTruthy()
    const manifest = await manifestRes.json()
    const slideFor = (id: string): number => {
      const q = manifest.questions.find((item: { id: string }) => item.id === id)
      expect(q, `question ${id} must be in the deck manifest`).toBeTruthy()
      return q.slide_index
    }

    // Layout slide with a frontmatter id.
    await page.goto(`/homelab/#/${slideFor('quiz-containers')}`)
    await expect.poll(activePrompt, { timeout: 15_000 }).toContain('How many containers run on deathstar?')

    // Plain question slide: the id comes from questions.json, not frontmatter.
    await page.goto(`/homelab/#/${slideFor('quiz-oracle-not')}`)
    await expect.poll(activePrompt, { timeout: 15_000 }).toContain('Which service does NOT run on the Oracle VMs?')
  })

  test('the result slide shows the correct answer and who submitted what', async ({ page, browser, request }) => {
    await login(page.context().request)

    const manifestRes = await request.get('/homelab/questions.json')
    expect(manifestRes.ok()).toBeTruthy()
    const manifest = await manifestRes.json()
    const question = manifest.questions.find((item: { id: string }) => item.id === 'quiz-containers')
    expect(question, 'quiz-containers must be in the deck manifest').toBeTruthy()

    const activePrompt = async (): Promise<string> => {
      const res = await page.context().request.get('/api/events/homelab/state')
      expect(res.ok()).toBeTruthy()
      return (await res.json()).active_question?.prompt ?? ''
    }

    await page.goto(`/homelab/#/${question.slide_index}`)
    await expect.poll(activePrompt, { timeout: 15_000 }).toContain('How many containers run on deathstar?')

    const adaCtx = await browser.newContext()
    const ada = await adaCtx.newPage()
    await ada.goto('/e/homelab')
    await enterAudience(ada, 'Ada')
    await expect(ada.locator('#live-card .prompt')).toContainText('How many containers run on deathstar?')
    await ada.locator('#live-card .option-btn', { hasText: '~70' }).click()
    await expect(ada.locator('#live-card .thanks')).toContainText('~70')

    const graceCtx = await browser.newContext()
    const grace = await graceCtx.newPage()
    await grace.goto('/e/homelab')
    await enterAudience(grace, 'Grace')
    await expect(grace.locator('#live-card .prompt')).toContainText('How many containers run on deathstar?')
    await grace.locator('#live-card .option-btn', { hasText: '~40' }).click()
    await expect(grace.locator('#live-card .thanks')).toContainText('~40')

    // The slide immediately after a question is its result slide.
    await page.goto(`/homelab/#/${question.slide_index + 1}`)
    await expect(page.locator('.lqr-correct')).toContainText('~70', { timeout: 15_000 })
    await expect(page.locator('.lqr-row', { hasText: 'Ada' })).toContainText('~70')
    await expect(page.locator('.lqr-row', { hasText: 'Grace' })).toContainText('~40')
    await expect(page.locator('.lqr-row.correct', { hasText: 'Ada' })).toHaveCount(1)
    await adaCtx.close()
    await graceCtx.close()
  })
})
