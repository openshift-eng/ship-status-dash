Feature: Team SLO workspace
  As a dashboard user
  I want to see a team's payload SLO and edit it when I own that team
  So that status and incident context stay on the team page

  Scenario: Summary shows the incident and opens the team workspace
    Given the TRT SLO is available
    When I open the main dashboard
    Then I should see "TRT SLO"
    And I should see "CI payload rejected"
    When I open the TRT SLO summary
    Then I should be on the team page for "TRT"
    And I should see the team heading "TRT Dashboard"
    And I should see "nightly-rejected"
    And I should see "3 Payload Streak"
    And I should see "Sub components"

  Scenario: Team SLO owner sees add and edit
    Given I am logged in as a TRT SLO owner
    When I open the TRT team SLO page
    Then I should see the "Add payload" button
    And I should see an Edit button for "nightly-rejected"
    And I should see an Edit button for "nightly-states"

  Scenario Outline: Both teams share the renderer and deep links with team-scoped edit rights
    Given both payload workspaces are available to a "<owner>" editor
    When I open the main dashboard
    And I follow the home stream chip for "<ownedStream>"
    Then the "<owner>" SLO shows "<ownedPayload>" in the linked "<ownedStream>" stream and not "<otherPayload>"
    And I should see the "Add payload" button
    And I should see an Edit button for "<ownedPayload>"
    When I open the main dashboard
    And I follow the home stream chip for "<otherStream>"
    Then the "<otherTeam>" SLO shows "<otherPayload>" in the linked "<otherStream>" stream and not "<ownedPayload>"
    And I should not see the "Add payload" button
    And I should not see the "Edit" button

    Examples:
      | owner         | ownedStream     | ownedPayload     | otherTeam     | otherStream     | otherPayload     |
      | TRT           | 5.1.0-0.nightly | nightly-rejected | patch-manager | 4.20            | patch-rejected   |
      | patch-manager | 4.20            | patch-rejected   | TRT           | 5.1.0-0.nightly | nightly-rejected |

  Scenario: A logged-out viewer sees Patch Manager's payloads but cannot edit them
    Given both payload workspaces are available to a "neither team" editor
    When I open the main dashboard
    And I follow the home stream chip for "4.20"
    Then the "patch-manager" SLO shows "patch-rejected" in the linked "4.20" stream and not "nightly-rejected"
    And the team page has no sub-components well
    And I should not see the "Add payload" button
    And I should not see the "Edit" button

  Scenario Outline: Unsupported workspace contracts retain the fallback
    Given I am logged in as a TRT SLO owner
    When I open a team SLO with workspace "<kind>" version <version>
    Then I should see "Unsupported SLO workspace"
    And I should not see the "Add payload" button

    Examples:
      | kind            | version |
      | payload_streams | 2       |
      | unknown         | 1       |

  Scenario: Component owner does not see SLO edit controls
    Given I am logged in as an admin for "Prow"
    When I open the TRT team SLO page
    Then I should not see the "Add payload" button
    And I should not see the "Edit" button

  Scenario: Logged-out user does not see SLO edit controls
    Given I am not logged in
    When I open the TRT team SLO page
    Then I should not see the "Add payload" button
    And I should not see the "Edit" button

  Scenario: Long unbroken payload note stays within its value column
    Given I am not logged in
    When I open the TRT team SLO page
    Then the payload note should wrap within its value column

  Scenario: Payload notes render Markdown safely
    Given I am not logged in
    When I open the TRT team SLO page with Markdown note examples
    Then the "nightly-markdown" payload note should render a link and list
    And the "nightly-markdown" payload note should render inline and fenced code
    And the "nightly-markdown" payload note should suppress unsafe URLs and raw HTML

  Scenario: Failed job details use the row width without narrow-screen overflow
    Given I am not logged in
    And the browser viewport is narrow
    When I open the TRT team SLO page
    Then the failed job name should be a linked heading
    And the failed job details should fit within the row
    And the failed job context links should be available
    When I collapse and expand the failed jobs
    And I select root cause "C1"
    Then root cause "C1" should receive focus

  Scenario: SLO component well has a history link to the sub-component page
    Given I am not logged in
    When I open the TRT team SLO page
    Then I should see the outage history button for "Incidents"
    When I click the outage history button for "Incidents"
    Then I should be on the sub-component page for "trt-incidents/incidents"

  Scenario: Home page SLO summary has a history link to the sub-component page
    Given the TRT SLO is available
    When I open the main dashboard
    Then I should see the outage history button for "Incidents"
    When I click the outage history button for "Incidents"
    Then I should be on the sub-component page for "trt-incidents/incidents"

  Scenario: Payload qualifiers use release-controller chip colors
    Given I am not logged in
    When I open the TRT team SLO page
    Then the "nightly-rejected" payload should show qualifier "dtk" as "Failed"
    And the "nightly-rejected" payload should show qualifier "fips" as "Passed"
    And the "nightly-states" payload should show qualifier "preview" as "Pending"
    And the "nightly-states" payload should show qualifier "sign" as "Accepted"
    And the "nightly-states" payload should show qualifier "gate" as "Rejected"

  Scenario: Completed payload outcomes are displayed independently of recorded job failures
    Given I am not logged in
    When I open the TRT team SLO page with completed payload outcomes
    Then the "failed-empty" payload shows a "Failed" phase with failure styling
    And the "failed-empty" payload shows a neutral empty jobs panel
    And the "rejected-empty" payload shows a "Rejected" phase with failure styling
    And the "rejected-empty" payload shows a neutral empty jobs panel
    And the "force-accepted-with-jobs" payload shows an Accepted phase and the override reason
    And the "force-accepted-with-jobs" payload shows the retained failed job without an all-clear check
    And the "force-accepted-empty" payload shows an Accepted phase and the override reason
    And the "force-accepted-empty" payload shows a neutral empty jobs panel
    And the "accepted-empty" payload shows an Accepted phase and an all-clear check
    And the stream with the latest Failed outcome has failure styling and still shows SLO met

  Scenario: Pending payloads appear above completed history without analysis or a health verdict
    Given I am logged in as a TRT SLO owner
    When I open the TRT team SLO page with pending payloads
    Then the "5.1.0-0.nightly" stream shows payloads "nightly-pending, nightly-states, nightly-rejected" in order
    And the "5.1.0-0.ci" stream shows payloads "ci-pending" in order
    And the "5.0.0-0.nightly" stream shows payloads "previous-nightly-completed" in order
    And the "5.0.0-0.ci" stream shows payloads "previous-ci-completed" in order
    And the "5.1.0-0.ci" stream has no status tint
    And the "nightly-pending" payload has a neutral Pending phase and a release controller link
    And the "ci-pending" payload has a neutral Pending phase and a release controller link
    And the "nightly-pending" payload shows its start time beside the Pending phase with the clock behind the jobs
    And the "nightly-pending" payload shows the exhausted job link and qualifier
    And the "nightly-pending" payload shows its investigation link
    And the "ci-pending" payload shows no job verdict
    And the "ci-pending" payload facts panel spans the row with its clock aligned to the row status icon
    And I should see an Edit button for "nightly-rejected"

  Scenario: Rejected payloads awaiting analysis stay visible beside the newest in-flight payload
    Given I am logged in as a TRT SLO owner
    When I open the TRT team SLO page with payloads awaiting analysis
    Then the "5.2.0-0.nightly" stream shows payloads "nightly-in-flight, nightly-completed, nightly-awaiting-analysis, nightly-awaiting-stale" in order
    And the "5.2.0-0.ci" stream shows payloads "ci-finished-first, ci-awaiting-analysis" in order
    And the "5.1.0-0.nightly" stream shows payloads "newer-awaiting-analysis" in order
    And the "5.1.0-0.ci" stream shows payloads "tie-awaiting-analysis, tie-completed" in order
    And the "nightly-in-flight" payload has a neutral Pending phase and a release controller link
    And the "nightly-awaiting-analysis" payload shows a Rejected analysis pending phase without an Edit button
    And the "ci-awaiting-analysis" payload shows a Rejected analysis pending phase without an Edit button
    And the "newer-awaiting-analysis" payload shows a Rejected analysis pending phase without an Edit button

  Scenario Outline: Pending jobs use a compact list at <width> pixels
    Given I am logged in as a TRT SLO owner
    And the browser viewport is <width> pixels wide
    When I open the TRT team SLO page with pending payloads
    Then the "nightly-pending" payload job list fits without extra space
    And the "nightly-pending" payload jobs follow the facts at <width> pixels
    And the "nightly-rejected" payload jobs follow the facts at <width> pixels
    And the pending jobs can be collapsed and expanded without overlapping facts
    And the "ci-pending" payload only takes up space for its metadata

    Examples:
      | width |
      | 1280  |
      | 768   |
      | 700   |
      | 390   |

  Scenario Outline: SLO layout, stream navigation, completed payloads and dialog cancellation work at <width> pixels
    Given I am logged in as a TRT SLO owner
    And the browser viewport is <width> pixels wide
    When I open the TRT team SLO page with configured streams
    Then the SLO summary and all configured streams fit without clipping
    And all payload facts and controls fit without clipping
    And the completed payload without jobs remains readable
    When I follow the multi stream from the SLO summary
    Then the multi stream is brought into view
    When I open Add payload and cancel
    Then the payload dialog is closed

    Examples:
      | width |
      | 1280  |
      | 700   |
      | 390   |

  Scenario: Editing a payload keeps the streak and existing link
    Given I am logged in as a TRT SLO owner
    When I open the TRT team SLO page
    And I edit the payload and save
    Then the payload save keeps recurring_count 3
    And the existing SLO link is not changed

  Scenario: Editing a qualifier updates the saved chip
    Given I am logged in as a TRT SLO owner
    When I open the TRT team SLO page
    And I change the "fips" qualifier state to "Failed" and save
    Then the payload save records qualifier "fips" as "Failed"
