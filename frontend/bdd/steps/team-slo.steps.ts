import { expect, type Locator, type Page } from '@playwright/test'
import { createBdd } from 'playwright-bdd'

import {
  installTeamSLOMocks,
  installTRTMarkdownSLOMocks,
  installTRTSLOMocks,
  json,
  PROTECTED,
  setupApiMocks,
} from '../fixtures/apiMocks'
import {
  mockForceAcceptReason,
  mockLongUnbrokenJobFailure,
  mockLongUnbrokenJobName,
  mockLongUnbrokenJobURL,
  mockLongUnbrokenPayloadNote,
  mockLongUnbrokenStreamName,
  mockPatchManagerTeamSLO,
  mockTRTAwaitingAnalysisTeamSLO,
  mockTRTCompletedOutcomesTeamSLO,
  mockTRTPayloadItem,
  mockTRTPendingTeamSLO,
  mockTRTQualifierStatesItem,
  mockTRTResponsiveStreams,
  mockTRTResponsiveTeamSLO,
  mockTRTSLOUser,
  mockTRTTeamSLO,
} from '../fixtures/mockData'
import { DashboardPage } from '../pages/DashboardPage'
import { TeamSLOPage } from '../pages/TeamSLOPage'

const { Given, When, Then } = createBdd()
const VIEWPORT_HEIGHT = 844
const FAILURE_TINT = 'rgb(239, 83, 80)'
const SUCCESS_TINT = 'rgb(76, 175, 80)'

let savedBodies: Array<{
  details?: {
    jobs?: Array<{ recurring_count?: number }>
    qualifiers?: Array<{ id: string; name: string; state: string; url: string }>
  }
}> = []
let linkCalls: string[] = []

Given('the TRT SLO is available', async ({ page }) => {
  await setupApiMocks(page)
  await installTRTSLOMocks(page)
})

Given('I am logged in as a TRT SLO owner', async ({ page }) => {
  await setupApiMocks(page, { authenticated: true })
  await page.route(`${PROTECTED}/api/user`, (route) => json(route, mockTRTSLOUser))
})

Given(
  'both payload workspaces are available to a {string} editor',
  async ({ page }, owner: string) => {
    const authenticated = owner !== 'neither team'
    await setupApiMocks(page, { authenticated })
    await installTeamSLOMocks(page, [mockTRTTeamSLO, mockPatchManagerTeamSLO])
    if (authenticated) {
      await page.route(`${PROTECTED}/api/user`, (route) =>
        json(route, { username: 'slo-editor', components: [], team_slos: [owner] }),
      )
    }
  },
)

When('I follow the home stream chip for {string}', async ({ page }, stream: string) => {
  await Promise.all([
    page.waitForResponse(
      (response) =>
        new URL(response.url()).pathname === '/api/sub-components' &&
        new URL(response.url()).searchParams.has('team'),
    ),
    page.getByRole('link', { name: `${stream}: SLO missed`, exact: true }).click(),
  ])
})

Then('the team page has no sub-components well', async ({ page }) => {
  await expect(page.getByRole('progressbar')).toHaveCount(0)
  await expect(page.getByText('Sub components', { exact: true })).toHaveCount(0)
  await expect(page.getByText('No sub-components match the current filters.')).toHaveCount(0)
})

Then(
  'the {string} SLO shows {string} in the linked {string} stream and not {string}',
  async ({ page }, team: string, payload: string, stream: string, otherPayload: string) => {
    await expect(page).toHaveURL(`/team/${encodeURIComponent(team)}#stream-${stream}`)
    await expect(page.locator('#slo').getByText(`${team} SLOs`, { exact: true })).toBeVisible()
    const section = page.locator(`[id="stream-${stream}"]`)
    await expect(section).toBeInViewport()
    await expect(section.getByRole('article', { name: payload, exact: true })).toBeVisible()
    await expect(payloadRow(page, otherPayload)).toHaveCount(0)
  },
)

When(
  'I open a team SLO with workspace {string} version {int}',
  async ({ page }, kind: string, version: number) => {
    await installTeamSLOMocks(page, [
      { ...mockTRTTeamSLO, workspace: { kind, schema_version: version } },
    ])
    await new TeamSLOPage(page).goto('TRT')
  },
)

Given('the browser viewport is narrow', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: VIEWPORT_HEIGHT })
})

Given('the browser viewport is {int} pixels wide', async ({ page }, width) => {
  await page.setViewportSize({ width, height: VIEWPORT_HEIGHT })
})

When('I open the main dashboard', async ({ page }) => {
  const dashboard = new DashboardPage(page)
  await dashboard.goto()
  await dashboard.heading.waitFor()
})

When('I open the TRT SLO summary', async ({ page }) => {
  await page.getByText('TRT SLO', { exact: true }).click()
})

When('I open the TRT team SLO page', async ({ page }) => {
  await installTRTSLOMocks(page)
  const userResponse = page.waitForResponse((response) => response.url().includes('/api/user'))
  const teamPage = new TeamSLOPage(page)
  await teamPage.goto('TRT')
  await userResponse
  await teamPage.heading('TRT').waitFor()
})

When('I open the TRT team SLO page with Markdown note examples', async ({ page }) => {
  await installTRTMarkdownSLOMocks(page)
  const teamPage = new TeamSLOPage(page)
  await teamPage.goto('TRT')
  await teamPage.heading('TRT').waitFor()
})

When('I open the TRT team SLO page with completed payload outcomes', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'light' })
  await installTRTSLOMocks(page, mockTRTCompletedOutcomesTeamSLO)
  await new TeamSLOPage(page).goto('TRT')
})

const expectOutcomeTint = async (locator: Locator, color: string) => {
  await expect(locator).toBeVisible()
  expect(await locator.evaluate((el) => getComputedStyle(el, '::before').backgroundColor)).toBe(
    color,
  )
}

Then(
  'the {string} payload shows a {string} phase with failure styling',
  async ({ page }, key, phase) => {
    const row = payloadRow(page, key)
    await expect(row.getByText(phase, { exact: true })).toBeVisible()
    await expectOutcomeTint(row, FAILURE_TINT)
  },
)

Then('the {string} payload shows a neutral empty jobs panel', async ({ page }, key) => {
  const row = payloadRow(page, key)
  await expect(row.getByText('No job results recorded')).toBeVisible()
  await expect(row.getByTestId('CheckCircleIcon')).toHaveCount(0)
})

Then(
  'the {string} payload shows an Accepted phase and the override reason',
  async ({ page }, key) => {
    const row = payloadRow(page, key)
    await expect(row.getByText('Accepted', { exact: true })).toBeVisible()
    await expect(row.getByText(mockForceAcceptReason)).toBeVisible()
    await expectOutcomeTint(row, SUCCESS_TINT)
  },
)

Then(
  'the {string} payload shows the retained failed job without an all-clear check',
  async ({ page }, key) => {
    const row = payloadRow(page, key)
    await expect(row.getByRole('button', { name: 'Failed blocking jobs' })).toBeVisible()
    await expect(row.getByRole('link', { name: 'retained-failed-job' })).toBeVisible()
    await expect(row.getByTestId('CheckCircleIcon')).toHaveCount(0)
  },
)

Then(
  'the {string} payload shows an Accepted phase and an all-clear check',
  async ({ page }, key) => {
    const row = payloadRow(page, key)
    await expect(row.getByText('Accepted', { exact: true })).toBeVisible()
    await expect(row.getByTestId('CheckCircleIcon')).toBeVisible()
  },
)

Then(
  'the stream with the latest Failed outcome has failure styling and still shows SLO met',
  async ({ page }) => {
    const stream = page.locator('[id="stream-5.1.0-0.nightly"]')
    await expectOutcomeTint(stream, FAILURE_TINT)
    await expect(stream.getByText('SLO met', { exact: true })).toBeVisible()
  },
)

When('I open the TRT team SLO page with pending payloads', async ({ page }) => {
  await page.clock.setFixedTime(new Date('2026-09-25T12:16:00Z'))
  await installTRTSLOMocks(page, mockTRTPendingTeamSLO)
  const teamPage = new TeamSLOPage(page)
  await teamPage.goto('TRT')
  await expect(page.getByRole('button', { name: 'Add payload' })).toBeVisible()
})

When('I open the TRT team SLO page with payloads awaiting analysis', async ({ page }) => {
  await page.clock.setFixedTime(new Date('2026-09-25T12:16:00Z'))
  await installTRTSLOMocks(page, mockTRTAwaitingAnalysisTeamSLO)
  const teamPage = new TeamSLOPage(page)
  await teamPage.goto('TRT')
  await expect(page.getByRole('button', { name: 'Add payload' })).toBeVisible()
})

Then(
  'the {string} payload shows a Rejected analysis pending phase without an Edit button',
  async ({ page }, key) => {
    const row = payloadRow(page, key)
    const phase = row.locator('.MuiChip-root').filter({ hasText: /^Rejected · analysis pending$/ })
    await expect(phase).toBeVisible()
    await expect(phase).toHaveClass(/MuiChip-colorError/)
    await expect(phase.locator('..').getByText(/^Finished /)).toBeVisible()
    await expect(row.getByText(/^Started /)).toHaveCount(0)
    await expect(row.getByRole('link', { name: 'Release controller' })).toHaveAttribute(
      'href',
      `https://example.com/${key}`,
    )
    await expect(row.getByRole('link', { name: 'Payload agent' })).toHaveCount(0)
    await expect(row.getByRole('button', { name: 'Failed blocking jobs' })).toBeVisible()
    await expect(row.getByRole('link', { name: 'e2e-hypershift-conformance' })).toBeVisible()
    await expect(row.getByRole('button', { name: 'Edit' })).toHaveCount(0)
  },
)

When('I open the TRT team SLO page with configured streams', async ({ page }) => {
  await page.clock.setFixedTime(new Date('2026-09-25T12:16:00Z'))
  await installTRTSLOMocks(page, mockTRTResponsiveTeamSLO)
  await new TeamSLOPage(page).goto('TRT')
  await expect(page.getByRole('button', { name: 'Add payload' })).toBeVisible()
})

const expectContentFits = async (locator: Locator) => {
  expect(await locator.count()).toBeGreaterThan(0)
  for (const element of await locator.all()) {
    await expect(element).toBeVisible()
    expect(
      await element.evaluate((node) => {
        const bounds = node.getBoundingClientRect()
        return (
          node.scrollWidth <= node.clientWidth + 1 &&
          bounds.left >= 0 &&
          bounds.right <= document.documentElement.clientWidth + 1
        )
      }),
      `Content should fit: ${await element.textContent()}`,
    ).toBe(true)
  }
}

Then('the SLO summary and all configured streams fit without clipping', async ({ page }) => {
  const summary = page.locator('#slo')
  await expect(summary).toBeVisible()
  await expectContentFits(summary)
  await expectContentFits(summary.locator('.MuiChip-label'))
  await expectContentFits(summary.getByText(mockLongUnbrokenStreamName, { exact: true }))
  for (const stream of mockTRTResponsiveStreams) {
    const chip = summary.locator(`a[href="#stream-${stream.name}"]`)
    await expect(chip).toBeVisible()
    await expect(chip).toHaveAttribute('href', `#stream-${stream.name}`)
    const well = page.locator(`[id="stream-${stream.name}"]`)
    await expectContentFits(well)
    await expectContentFits(well.getByText(stream.name, { exact: true }))
    await expectContentFits(well.getByText(/^SLO (met|missed)$/))
  }
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= document.documentElement.clientWidth,
    ),
  ).toBe(true)
})

Then('all payload facts and controls fit without clipping', async ({ page }) => {
  await expectContentFits(page.getByRole('article'))
  await expectContentFits(page.getByRole('article').locator('dd, dd .MuiChip-label, button'))
  for (const toggle of await page.getByRole('button', { name: /Failed blocking jobs/ }).all()) {
    const box = await toggle.boundingBox()
    expect(box).not.toBeNull()
    expect(box!.height).toBeGreaterThanOrEqual(44)
  }
})

Then('the completed payload without jobs remains readable', async ({ page }) => {
  const row = payloadRow(page, '5.1.0-0.nightly-multi-2026-09-25-120000')
  await expectContentFits(row.locator('dd'))
  await expect(row.getByText('Accepted', { exact: true })).toBeVisible()
  await expect(row.getByText('Finished 16 minutes ago', { exact: true })).toBeVisible()
  await expect(row.getByTestId('CheckCircleIcon')).toBeVisible()
})

When('I follow the multi stream from the SLO summary', async ({ page }) => {
  await page
    .locator('#slo')
    .getByRole('link', { name: '5.1.0-0.nightly-multi: SLO missed' })
    .click()
})

Then('the multi stream is brought into view', async ({ page }) => {
  await expect(page).toHaveURL(/#stream-5\.1\.0-0\.nightly-multi$/)
  const heading = page.getByText('5.1.0-0.nightly-multi', { exact: true }).last()
  await expect(heading).toBeInViewport()
})

When('I open Add payload and cancel', async ({ page }) => {
  await page.getByRole('button', { name: 'Add payload' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).toBeVisible()
  await dialog.getByRole('button', { name: 'Cancel', exact: true }).click()
})

Then('the payload dialog is closed', async ({ page }) => {
  await expect(page.getByRole('dialog')).toBeHidden()
})

Then('the {string} stream shows payloads {string} in order', async ({ page }, stream, keys) => {
  const rows = page.locator(`[id="stream-${stream}"]`).getByRole('article')
  const expected = keys.split(', ')
  await expect(rows).toHaveCount(expected.length)
  for (const [index, key] of expected.entries()) {
    await expect(rows.nth(index)).toHaveAttribute('aria-label', key)
  }
  expect(
    await rows.evaluateAll((elements) => new Set(elements.map((row) => row.parentElement)).size),
  ).toBe(1)
})

Then('the {string} stream has no status tint', async ({ page }, stream) => {
  const well = page.locator(`[id="stream-${stream}"]`)
  await expect(well).toBeVisible()
  expect(await well.evaluate((element) => getComputedStyle(element, '::before').content)).toBe(
    'none',
  )
})

Then(
  'the {string} payload has a neutral Pending phase and a release controller link',
  async ({ page }, key) => {
    const row = payloadRow(page, key)
    await expect(row.getByText('Pending', { exact: true })).toBeVisible()
    const phase = row.locator('.MuiChip-root').filter({ hasText: /^Pending$/ })
    await expect(phase).not.toHaveClass(/MuiChip-color(?:Success|Error|Warning)/)
    await expect(phase.getByTestId('ScheduleIcon')).toHaveCount(0)
    const clock = row.getByTestId('ScheduleIcon')
    await expect(clock).toBeVisible()
    await expect(clock).toHaveAttribute('aria-hidden', 'true')
    await expect(row).not.toHaveCSS('background-color', 'rgba(0, 0, 0, 0)')
    const payload = row.locator('dd').first()
    await expect(payload.getByText(key, { exact: true })).toBeVisible()
    await expect(payload.getByRole('link', { name: 'Release controller' })).toHaveAttribute(
      'href',
      `https://example.com/${key}`,
    )
    await expect(row.getByRole('link', { name: 'Payload agent' })).toHaveCount(0)
    await expect(row.getByText('Note', { exact: true })).toHaveCount(0)
    await expect(row.getByTestId('markdown-content')).toHaveCount(0)
    await expect(
      row.getByText(/Finished|Root causes|Payload Streak|Later passed|Synthetic/),
    ).toHaveCount(0)
    await expect(row.getByRole('button', { name: 'Edit' })).toHaveCount(0)
  },
)

Then(
  'the {string} payload shows its start time beside the Pending phase with the clock behind the jobs',
  async ({ page }, key) => {
    const row = payloadRow(page, key)
    const phase = row.locator('.MuiChip-root').filter({ hasText: /^Pending$/ })
    const phaseValue = phase.locator('..')
    await expect(phaseValue.getByText('Started 15 minutes ago', { exact: true })).toBeVisible()
    await expect(phaseValue.getByTestId('ScheduleIcon')).toHaveCount(0)
    await expectClockBehindJobs(row)
  },
)

Then(
  'the {string} payload facts panel spans the row with its clock aligned to the row status icon',
  async ({ page }, key) => {
    const row = payloadRow(page, key)
    const facts = row.locator('dl').locator('..')
    const [rowBox, factsBox] = await Promise.all([row.boundingBox(), facts.boundingBox()])
    expect(rowBox).not.toBeNull()
    expect(factsBox).not.toBeNull()
    expect(factsBox!.width / rowBox!.width).toBeGreaterThan(0.9)
    await expectClockCenteredInStatusColumn(row)
  },
)

Then('the {string} payload shows the exhausted job link and qualifier', async ({ page }, key) => {
  const row = payloadRow(page, key)
  const heading = row.getByRole('button', {
    name: 'Failed blocking jobs with exhausted retries',
    exact: true,
  })
  const job = row.getByRole('link', { name: 'exhausted-e2e-job' })
  await expect(heading).toHaveAttribute('aria-expanded', 'true')
  await expect(job).toHaveAttribute('href', 'https://example.com/exhausted-job')
  await heading.click()
  await expect(heading).toHaveAttribute('aria-expanded', 'false')
  await expect(job).toHaveCount(0)
  await heading.click()
  await expect(job).toBeVisible()
  await expect(row.getByRole('link', { name: 'dtk: Failed' })).toHaveAttribute(
    'href',
    'https://example.com/qualifier/driver-toolkit',
  )
})

Then('the {string} payload shows its investigation link', async ({ page }, key) => {
  await expect(payloadRow(page, key).getByRole('link', { name: 'other' })).toHaveAttribute(
    'href',
    'https://example.com/pending-investigation',
  )
})

Then('the {string} payload shows no job verdict', async ({ page }, key) => {
  const row = payloadRow(page, key)
  await expect(row.getByRole('img', { name: 'No failed blocking jobs' })).toHaveCount(0)
  await expect(
    row.getByRole('button', {
      name: 'Failed blocking jobs with exhausted retries',
      exact: true,
    }),
  ).toHaveCount(0)
  await expect(row.getByRole('list')).toHaveCount(0)
})

Then('the {string} payload job list fits without extra space', async ({ page }, key) => {
  const row = payloadRow(page, key)
  const jobs = row.getByRole('listitem')
  await expect(jobs).toHaveCount(2)
  await expect(row.getByRole('link', { name: mockLongUnbrokenJobName })).toHaveAttribute(
    'href',
    mockLongUnbrokenJobURL,
  )

  const extraHeights = await jobs.evaluateAll((items) =>
    items.map((item) => {
      const jobLink = item.querySelector('a')!
      return item.getBoundingClientRect().height - jobLink.getBoundingClientRect().height
    }),
  )
  for (const extraHeight of extraHeights) {
    expect(extraHeight).toBeLessThan(24)
  }

  const { fits, gapBelowContent } = await row.evaluate((element) => {
    const bottomInset = (node: Element) => {
      const { paddingBottom, borderBottomWidth } = getComputedStyle(node)
      return parseFloat(paddingBottom) + parseFloat(borderBottomWidth)
    }
    const facts = element.querySelector('dl')!
    const factsBottom = facts.getBoundingClientRect().bottom + bottomInset(facts.parentElement!)
    // Measure the job content directly so a stretched panel cannot hide the gap.
    const jobContentBottoms = Array.from(
      element.querySelectorAll('button, li a'),
      (node) => node.getBoundingClientRect().bottom,
    )
    return {
      fits: element.scrollWidth <= element.clientWidth,
      gapBelowContent:
        element.getBoundingClientRect().bottom -
        bottomInset(element) -
        Math.max(factsBottom, ...jobContentBottoms),
    }
  })
  expect(fits).toBe(true)
  expect(gapBelowContent, 'Unused space below pending content').toBeLessThan(8)
})

Then(
  'the {string} payload jobs follow the facts at {int} pixels',
  async ({ page }, key: string, width: number) => {
    const row = payloadRow(page, key)
    const facts = row.locator('dl').locator('..')
    const toggle = row.getByRole('button', { name: /Failed blocking jobs/ })
    await expect(toggle).toHaveAttribute('aria-expanded', 'true')
    const [factsBox, jobsBox] = await Promise.all([
      facts.boundingBox(),
      toggle.locator('..').boundingBox(),
    ])
    expect(factsBox).not.toBeNull()
    expect(jobsBox).not.toBeNull()
    if (width < 800) {
      expect(jobsBox!.y).toBeGreaterThanOrEqual(factsBox!.y + factsBox!.height)
      expect(Math.abs(jobsBox!.x - factsBox!.x)).toBeLessThan(1)
      expect(Math.abs(jobsBox!.width - factsBox!.width)).toBeLessThan(1)
    } else {
      expect(jobsBox!.x).toBeGreaterThanOrEqual(factsBox!.x + factsBox!.width)
      expect(Math.abs(jobsBox!.y - factsBox!.y)).toBeLessThan(1)
    }
    if (key === 'nightly-pending') {
      await expectClockBehindJobs(row)
    }
  },
)

Then(
  'the pending jobs can be collapsed and expanded without overlapping facts',
  async ({ page }) => {
    const row = payloadRow(page, 'nightly-pending')
    const toggle = row.getByRole('button', { name: 'Failed blocking jobs with exhausted retries' })
    const job = row.getByRole('link', { name: 'exhausted-e2e-job' })
    await toggle.click()
    await expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await expect(job).toHaveCount(0)
    await expect(row.getByRole('link', { name: 'Release controller' })).toBeVisible()
    await expectClockBehindJobs(row)
    await toggle.click()
    await expect(toggle).toHaveAttribute('aria-expanded', 'true')
    await expect(job).toBeVisible()
    await expectClockBehindJobs(row)
  },
)

const expectClockBehindJobs = async (row: Locator) => {
  const clock = row.getByTestId('ScheduleIcon')
  const jobs = row.getByRole('button', { name: /Failed blocking jobs/ }).locator('..')
  const facts = row.locator('dl').locator('..')
  await expect(clock).toBeVisible()
  const [clockBox, jobsBox, factsBox] = await Promise.all([
    clock.boundingBox(),
    jobs.boundingBox(),
    facts.boundingBox(),
  ])
  expect(clockBox).not.toBeNull()
  expect(jobsBox).not.toBeNull()
  expect(factsBox).not.toBeNull()
  expect(
    Math.abs(clockBox!.x + clockBox!.width / 2 - jobsBox!.x - jobsBox!.width / 2),
  ).toBeLessThan(1)
  expect(
    Math.abs(clockBox!.y + clockBox!.height / 2 - jobsBox!.y - jobsBox!.height / 2),
  ).toBeLessThan(1)
  expect(
    clockBox!.x >= factsBox!.x + factsBox!.width || clockBox!.y >= factsBox!.y + factsBox!.height,
    'The Pending clock stays outside the facts panel',
  ).toBe(true)
}

Then('the {string} payload only takes up space for its metadata', async ({ page }, key) => {
  const row = payloadRow(page, key)
  const gapBelowFacts = await row.evaluate((element) => {
    const facts = element.querySelector('dl')!.parentElement!
    return (
      element.getBoundingClientRect().bottom -
      facts.getBoundingClientRect().bottom -
      parseFloat(getComputedStyle(element).paddingBottom)
    )
  })
  expect(gapBelowFacts).toBeLessThan(1)
})

const payloadEditButton = (page: Page, itemKey: string) =>
  page
    .getByText(itemKey, { exact: true })
    .locator('xpath=ancestor::div[.//button[normalize-space()="Edit"]][1]')
    .getByRole('button', { name: 'Edit' })

Then('I should see an Edit button for {string}', async ({ page }, itemKey: string) => {
  await expect(payloadEditButton(page, itemKey)).toBeVisible()
})

const capturePayloadSave = async (page: Page) => {
  savedBodies = []
  linkCalls = []
  await page.route(`${PROTECTED}/api/teams/**`, async (route) => {
    const url = route.request().url()
    const method = route.request().method()
    if (method === 'PUT' && url.endsWith('/slo/items')) {
      savedBodies.push(route.request().postDataJSON())
      return json(route, mockTRTPayloadItem)
    }
    linkCalls.push(`${method} ${url}`)
    return json(route, { error: 'unexpected' }, 500)
  })
}

const savePayloadDialog = async (page: Page) => {
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toBeHidden()
}

When('I edit the payload and save', async ({ page }) => {
  await capturePayloadSave(page)
  await payloadEditButton(page, 'nightly-rejected').click()
  await page.getByRole('dialog').waitFor()
  await savePayloadDialog(page)
})

When(
  'I change the {string} qualifier state to {string} and save',
  async ({ page }, name: string, state: string) => {
    await capturePayloadSave(page)
    await payloadEditButton(page, 'nightly-rejected').click()
    const dialog = page.getByRole('dialog')
    await dialog.waitFor()
    await dialog.getByRole('button', { name: /Qualifiers/ }).click()
    const entry = dialog
      .locator('input[value="' + name + '"]')
      .locator('xpath=ancestor::div[.//*[@role="combobox"]][1]')
    await entry.getByRole('combobox', { name: 'State' }).click()
    await page.getByRole('option', { name: state, exact: true }).click()
    await savePayloadDialog(page)
  },
)

Then('I should see {string}', async ({ page }, text: string) => {
  await expect(page.getByText(text, { exact: true }).first()).toBeVisible()
})

Then('the payload note should wrap within its value column', async ({ page }) => {
  const note = page.getByText(mockLongUnbrokenPayloadNote, { exact: true })
  await expect(note).toBeVisible()
  expect(await note.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true)
})

const payloadRow = (page: Page, itemKey: string) =>
  page.getByRole('article', { name: itemKey, exact: true })

const expectClockCenteredInStatusColumn = async (row: Locator) => {
  const clock = row.getByTestId('ScheduleIcon')
  await expect(clock).toBeVisible()

  const [clockBox, rowBox, statusColumnCenter] = await Promise.all([
    clock.boundingBox(),
    row.boundingBox(),
    row.evaluate((element) => {
      const style = getComputedStyle(element)
      const columns = style.gridTemplateColumns.match(/[\d.]+px/g)?.map(parseFloat) ?? []
      const contentLeft =
        element.getBoundingClientRect().left +
        parseFloat(style.borderLeftWidth) +
        parseFloat(style.paddingLeft)
      if (columns.length === 1) {
        return contentLeft + columns[0] / 2
      }
      return contentLeft + columns[0] + parseFloat(style.columnGap) + columns[1] / 2
    }),
  ])
  expect(clockBox).not.toBeNull()
  expect(rowBox).not.toBeNull()
  expect(Math.abs(clockBox!.x + clockBox!.width / 2 - statusColumnCenter)).toBeLessThan(2)
  expect(
    Math.abs(clockBox!.y + clockBox!.height / 2 - rowBox!.y - rowBox!.height / 2),
  ).toBeLessThan(2)
}

const payloadFacts = (page: Page, itemKey: string) =>
  page.getByText(itemKey, { exact: true }).locator('xpath=ancestor::dl')

Then(
  'the {string} payload note should render a link and list',
  async ({ page }, itemKey: string) => {
    const note = payloadFacts(page, itemKey).getByTestId('markdown-content')
    const link = note.getByRole('link', { name: 'release notes' })
    await expect(link).toHaveAttribute('href', 'https://example.com/release-notes')
    await expect(link).toHaveAttribute('target', '_blank')
    await expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    await expect(note.locator('ul > li')).toHaveText([
      'review the blocking jobs',
      'confirm the payload',
    ])
  },
)

Then(
  'the {string} payload note should render inline and fenced code',
  async ({ page }, itemKey: string) => {
    const note = payloadFacts(page, itemKey).getByTestId('markdown-content')
    await expect(note.locator(':not(pre) > code')).toHaveText('oc adm release info')
    await expect(note.locator('pre > code')).toContainText('payload accepted')
  },
)

Then(
  'the {string} payload note should suppress unsafe URLs and raw HTML',
  async ({ page }, itemKey: string) => {
    const note = payloadFacts(page, itemKey).getByTestId('markdown-content')
    const unsafeLinkText = note.getByText('unsafe payload link', { exact: true })
    await expect(unsafeLinkText).toBeVisible()
    expect(
      await unsafeLinkText.evaluate(
        (element) => element.closest('a')?.hasAttribute('href') ?? false,
      ),
    ).toBe(false)
    await expect(note.locator('script, strong')).toHaveCount(0)
    await expect(note.getByText('Safe payload text', { exact: true })).toBeVisible()
  },
)

Then('the failed job name should be a linked heading', async ({ page }) => {
  const heading = page.getByRole('heading', { level: 4, name: mockLongUnbrokenJobName })
  await expect(heading).toBeVisible()
  await expect(heading.getByRole('link')).toHaveAttribute('href', 'https://example.com/payload/job')
})

Then('the failed job details should fit within the row', async ({ page }) => {
  const heading = page.getByRole('heading', { level: 4, name: mockLongUnbrokenJobName })
  const row = page.getByRole('listitem').filter({ has: heading })
  const failure = row.getByText(mockLongUnbrokenJobFailure, { exact: true })
  await expect(failure).toBeVisible()

  const fits = await row.evaluate(
    (element) =>
      element.scrollWidth <= element.clientWidth &&
      document.documentElement.scrollWidth <= document.documentElement.clientWidth,
  )
  expect(fits).toBe(true)

  const [rowBox, failureBox] = await Promise.all([row.boundingBox(), failure.boundingBox()])
  expect(rowBox).not.toBeNull()
  expect(failureBox).not.toBeNull()
  expect(failureBox!.width).toBeGreaterThan(rowBox!.width * 0.9)
})

Then('the failed job context links should be available', async ({ page }) => {
  await expect(page.getByText('3 Payload Streak', { exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Prow run' })).toHaveAttribute(
    'href',
    'https://example.com/payload/job/later-pass',
  )
  await expect(page.getByRole('button', { name: /Root cause C1:/ })).toBeVisible()
})

When('I collapse and expand the failed jobs', async ({ page }) => {
  await page.getByRole('button', { name: 'Failed blocking jobs' }).click()
  await expect(page.getByRole('heading', { level: 4, name: mockLongUnbrokenJobName })).toBeHidden()
  await page.getByRole('button', { name: '1 blocking job failed' }).click()
})

When('I select root cause {string}', async ({ page }, causeID: string) => {
  await page.getByRole('button', { name: new RegExp(`Root cause ${causeID}:`) }).click()
})

Then('root cause {string} should receive focus', async ({ page }, causeID: string) => {
  const cause = page.getByText(causeID, { exact: true }).last().locator('..').locator('..')
  await expect(cause).toBeFocused()
})

Then(
  'I should see the outage history button for {string}',
  async ({ page }, subComponent: string) => {
    await expect(
      page.getByRole('button', { name: `View ${subComponent} outage history` }),
    ).toBeVisible()
  },
)

When('I click the outage history button for {string}', async ({ page }, subComponent: string) => {
  await page.getByRole('button', { name: `View ${subComponent} outage history` }).click()
})

Then('I should be on the sub-component page for {string}', async ({ page }, path: string) => {
  await page.waitForURL(`**/${path}`)
})

Then(
  'the {string} payload should show qualifier {string} as {string}',
  async ({ page }, itemKey: string, name: string, state: string) => {
    const chip = payloadFacts(page, itemKey).getByRole('link', { name: `${name}: ${state}` })
    const qualifier = [mockTRTPayloadItem, mockTRTQualifierStatesItem]
      .flatMap((item) => item.details.qualifiers ?? [])
      .find((item) => item.name === name && item.state === state)
    await expect(chip).toBeVisible()
    await expect(chip).toHaveText(name)
    await expect(chip).toHaveAttribute('href', qualifier?.url ?? '')
    await expect(chip).toHaveAttribute('data-qualifier-state', state)
  },
)

Then(
  'the payload save records qualifier {string} as {string}',
  async ({ page: _page }, name: string, state: string) => {
    expect(savedBodies).toHaveLength(1)
    const qualifier = savedBodies[0].details?.qualifiers?.find((item) => item.name === name)
    expect(qualifier?.state).toBe(state)
  },
)

Then('the payload save keeps recurring_count 3', async () => {
  expect(savedBodies).toHaveLength(1)
  expect(savedBodies[0].details?.jobs?.[0]?.recurring_count).toBe(3)
  expect(savedBodies[0].details?.qualifiers).toEqual(mockTRTPayloadItem.details.qualifiers)
})

Then('the existing SLO link is not changed', async () => {
  expect(linkCalls).toEqual([])
})
