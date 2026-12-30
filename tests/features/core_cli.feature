Feature: Core CLI journeys that run without an AI tool

  Scenario: Printing the version
    Given the determined CLI binary is available
    When the user runs "determined -version"
    Then the CLI exits with code 0
    And stdout matches "determined [0-9]+[.][0-9]+[.][0-9]+"
    And stderr is empty

  Scenario: Rejecting plan creation and review together
    Given the determined CLI binary is available
    When the user runs "determined -plan goal -review-plan"
    Then the CLI exits with code 2
    And stderr contains "-plan and -review-plan cannot be used together"
    And stdout is empty

  Scenario: Rejecting interactive mode without a session mode
    Given the determined CLI binary is available
    When the user runs "determined -interactive"
    Then the CLI exits with code 2
    And stderr contains "-interactive requires -plan or -exec"
    And stdout is empty

  Scenario: Rejecting a removed flag with its replacement
    Given the determined CLI binary is available
    When the user runs "determined --max-specialist-rounds 2"
    Then the CLI exits with code 2
    And stderr contains "--max-specialist-rounds was removed; use --remediation-budget"
    And stdout is empty

  Scenario: Reporting that no live session can be linked
    Given no determined session is running
    When the user runs "determined -link"
    Then the CLI exits with code 1
    And stderr contains "no running interactive session found"
    And stdout is empty

  Scenario: Reporting that no live session can answer a chat question
    Given no determined session is running
    When the user runs "determined -chat -m 'what is the status?'"
    Then the CLI exits with code 1
    And stderr contains "no running interactive session found"
    And stdout is empty

  Scenario: Rejecting an execution model when no execution phase can run
    Given the determined CLI binary is available
    When the user runs "determined -review-plan -exec-model opus"
    Then the CLI exits with code 2
    And stderr contains "-exec-model requires an execution phase"
    And stdout is empty
