import XCTest

final class EntUITests: XCTestCase {
    override func setUp() {
        continueAfterFailure = false
    }

    private func launch(_ arguments: [String] = ["-demo"]) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = arguments
        app.launch()
        return app
    }

    private func snap(_ name: String) {
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }

    private func open(_ title: String, in app: XCUIApplication) {
        let row = app.buttons.containing(NSPredicate(format: "label CONTAINS %@", title)).firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 10), "missing row \(title)")
        row.tap()
    }

    private func any(_ identifier: String, in app: XCUIApplication) -> XCUIElement {
        app.descendants(matching: .any)[identifier]
    }

    private func labelled(_ text: String, in app: XCUIApplication) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", text)).firstMatch
    }

    private func reveal(_ element: XCUIElement, in app: XCUIApplication) -> Bool {
        for _ in 0..<6 {
            if element.waitForExistence(timeout: 2), element.isHittable { return true }
            app.swipeUp()
        }
        return element.exists
    }

    private func back(_ app: XCUIApplication) {
        app.navigationBars.buttons.element(boundBy: 0).tap()
    }

    func testSignInScreen() {
        let app = launch(["-demo-signed-out", "-lastServer", ""])
        XCTAssertTrue(app.staticTexts["Sign in to ent"].waitForExistence(timeout: 10))
        XCTAssertFalse(any("serverField", in: app).exists)
        snap("00-sign-in")
        app.buttons["hostedButton"].tap()
        XCTAssertTrue(app.staticTexts["Approve this iPhone"].waitForExistence(timeout: 10))
        snap("00-sign-in-code")
    }

    func testSignInWithOwnServer() {
        let app = launch(["-demo-signed-out", "-lastServer", ""])
        XCTAssertTrue(app.staticTexts["Sign in to ent"].waitForExistence(timeout: 10))
        app.buttons["ownServerButton"].tap()
        let field = any("serverField", in: app)
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        field.tap()
        field.typeText("demo.ent.invalid")
        snap("00-sign-in-own-server")
        app.buttons["continueButton"].tap()
        XCTAssertTrue(app.staticTexts["Approve this iPhone"].waitForExistence(timeout: 10))
    }

    func testGoingBackFromYourOwnServerToTheHostedOne() {
        let app = launch(["-demo-signed-out", "-lastServer", "demo.ent.invalid"])
        let back = app.buttons["hostedInsteadButton"]
        XCTAssertTrue(back.waitForExistence(timeout: 10))
        back.tap()
        XCTAssertTrue(app.buttons["hostedButton"].waitForExistence(timeout: 5))
        XCTAssertFalse(any("serverField", in: app).exists)
    }

    func testSignInOpensOnYourOwnServerWhenYouCameFromOne() {
        let app = launch(["-demo-signed-out", "-lastServer", "demo.ent.invalid"])
        let field = any("serverField", in: app)
        XCTAssertTrue(field.waitForExistence(timeout: 10))
        XCTAssertEqual(field.value as? String, "demo.ent.invalid")
    }

    func testFollowAndSteerSessions() {
        let app = launch()
        XCTAssertTrue(app.staticTexts["Needs you"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.staticTexts["Working"].exists)
        snap("01-sessions")

        open("Fix the flaky checkout test", in: app)
        XCTAssertTrue(app.collectionViews["transcript"].waitForExistence(timeout: 10))
        XCTAssertTrue(labelled("Run the checkout test 20 times", in: app).waitForExistence(timeout: 10))
        snap("02-transcript")
        let composer = any("composer", in: app)
        XCTAssertTrue(composer.waitForExistence(timeout: 5))
        composer.tap()
        composer.typeText("Thanks, also update the changelog.")
        app.buttons["send"].tap()
        XCTAssertTrue(labelled("Thanks, also update the changelog.", in: app).waitForExistence(timeout: 10))
        snap("03-queued-message")
        back(app)

        open("Choose a database for the ingest job", in: app)
        XCTAssertTrue(app.staticTexts["Which database should the ingest job write to?"].waitForExistence(timeout: 10))
        snap("04-question")
        app.buttons.containing(NSPredicate(format: "label BEGINSWITH %@", "Postgres")).firstMatch.tap()
        XCTAssertTrue(app.staticTexts["Sending your answer…"].waitForExistence(timeout: 5))
        back(app)

        open("Clean rebuild before the release", in: app)
        XCTAssertTrue(app.staticTexts["Do you want to proceed?"].waitForExistence(timeout: 10))
        snap("05-approval")
        app.buttons["promptOption0"].tap()
        XCTAssertTrue(app.staticTexts["Do you want to proceed?"].waitForNonExistence(timeout: 10))
        back(app)

        app.buttons["newSession"].tap()
        let prompt = any("newSessionPrompt", in: app)
        XCTAssertTrue(prompt.waitForExistence(timeout: 5))
        prompt.tap()
        prompt.typeText("Add a health check endpoint")
        snap("06-new-session")
        app.buttons["startSession"].tap()
        XCTAssertTrue(app.collectionViews["transcript"].waitForExistence(timeout: 10))
    }

    func testSandboxesAndSettings() {
        let app = launch()
        app.tabBars.buttons["Sandboxes"].tap()
        XCTAssertTrue(labelled("web-app", in: app).waitForExistence(timeout: 10))
        snap("07-sandboxes")
        open("web-app", in: app)
        XCTAssertTrue(reveal(app.staticTexts["Previews"], in: app))
        snap("08-sandbox")
        back(app)
        app.tabBars.buttons["Settings"].tap()
        XCTAssertTrue(labelled("Demo User", in: app).waitForExistence(timeout: 10))
        snap("09-settings")
    }

    func testRoutines() {
        let app = launch()
        app.tabBars.buttons["Routines"].tap()
        XCTAssertTrue(labelled("Run the test suite", in: app).waitForExistence(timeout: 10))
        XCTAssertTrue(app.staticTexts["Routines"].exists)
        snap("10-routines")
        open("Run the test suite", in: app)
        XCTAssertTrue(labelled("All 214 tests passed", in: app).waitForExistence(timeout: 10))
        snap("11-routine")
        app.buttons.containing(NSPredicate(format: "label CONTAINS %@", "Run Now")).firstMatch.tap()
        let pause = app.buttons.containing(NSPredicate(format: "label CONTAINS %@", "Pause")).firstMatch
        wait(for: [expectation(for: NSPredicate(format: "isEnabled == true"), evaluatedWith: pause)], timeout: 5)
        pause.tap()
        XCTAssertTrue(labelled("Paused", in: app).waitForExistence(timeout: 10))
        back(app)
        any("newRoutine", in: app).tap()
        let prompt = any("routinePrompt", in: app)
        XCTAssertTrue(prompt.waitForExistence(timeout: 5))
        prompt.tap()
        prompt.typeText("Check the error logs and summarize anything new")
        snap("12-new-routine")
        any("createRoutine", in: app).tap()
        XCTAssertTrue(labelled("Check the error logs and summarize", in: app).waitForExistence(timeout: 10))
    }

    func testSandboxManagement() {
        let app = launch()
        app.tabBars.buttons["Sandboxes"].tap()
        XCTAssertTrue(labelled("web-stack", in: app).waitForExistence(timeout: 10))
        any("newSandbox", in: app).tap()
        XCTAssertTrue(labelled("Medium", in: app).waitForExistence(timeout: 5))
        snap("13-new-sandbox")
        app.buttons["Cancel"].tap()
        open("web-app", in: app)
        XCTAssertTrue(labelled("Memory", in: app).waitForExistence(timeout: 10))
        snap("14-sandbox-stats")
        any("sandboxMenu", in: app).tap()
        XCTAssertTrue(app.buttons["Save as Template"].waitForExistence(timeout: 5))
        snap("15-sandbox-menu")
        app.buttons["Rename"].tap()
        XCTAssertTrue(app.alerts["Rename Sandbox"].waitForExistence(timeout: 5))
        app.alerts["Rename Sandbox"].buttons["Cancel"].tap()
        back(app)
        app.tabBars.buttons["Settings"].tap()
        XCTAssertTrue(labelled("Work", in: app).waitForExistence(timeout: 10))
        XCTAssertTrue(labelled("5-hour limit", in: app).exists)
        snap("16-settings-claude")
        open("Environment variables", in: app)
        XCTAssertTrue(labelled("OPENAI_API_KEY", in: app).waitForExistence(timeout: 10))
        snap("17-environment")
    }

    func testExtensionPage() {
        let app = launch()
        app.tabBars.buttons["Settings"].tap()
        open("Billing", in: app)
        XCTAssertTrue(labelled("Credit left", in: app).waitForExistence(timeout: 10))
        snap("18-extension-page")
        let save = app.buttons["Save"]
        XCTAssertTrue(reveal(save, in: app))
        save.tap()
        let saved = labelled("Receipts go to", in: app)
        for _ in 0..<4 where !saved.waitForExistence(timeout: 3) {
            app.swipeDown()
        }
        XCTAssertTrue(saved.exists)
        snap("19-extension-page-saved")
    }

    func testLongTranscriptScrolling() {
        let app = launch()
        open("Refactor the billing module", in: app)
        let transcript = app.collectionViews["transcript"]
        XCTAssertTrue(transcript.waitForExistence(timeout: 10))
        XCTAssertTrue(labelled("Done with step 250.", in: app).waitForExistence(timeout: 15))
        let options = XCTMeasureOptions()
        options.iterationCount = 3
        measure(metrics: [XCTOSSignpostMetric.scrollDecelerationMetric, XCTOSSignpostMetric.scrollDraggingMetric], options: options) {
            transcript.swipeDown(velocity: .fast)
            transcript.swipeDown(velocity: .fast)
            transcript.swipeUp(velocity: .fast)
            transcript.swipeUp(velocity: .fast)
        }
    }

    func testLaunchPerformance() {
        measure(metrics: [XCTApplicationLaunchMetric()]) {
            XCUIApplication().launch()
        }
    }
}
