import XCTest

/// Uses the app like a person. scripts/app-check.sh starts the server, invites a
/// person for every test, and checks the database when the tests are over.
@MainActor final class GateUITests: XCTestCase {
    private let app = XCUIApplication()
    private let system = XCUIApplication(bundleIdentifier: "com.apple.springboard")

    override func setUp() {
        continueAfterFailure = false
        // The question comes when the system is ready for it. In a fresh
        // simulator that is a minute after the start, in the middle of some test.
        addUIInterruptionMonitor(withDescription: "May gate send notifications?") { alert in
            MainActor.assumeIsolated {
                guard alert.buttons["Allow"].exists else { return false }
                alert.buttons["Allow"].tap()
                Self.isAllowed = true
                return true
            }
        }
    }

    func testJoinAndStay() throws {
        app.open(try link())
        see(app.staticTexts[try variable("GATE_SERVER")]) // nothing is sent before the person has seen the address
        look("consent")
        tap(app.buttons["Sign In"])
        see(app.navigationBars["Inbox"])

        app.terminate()
        app.launch()
        see(app.staticTexts["Nothing to Approve"]) // the login still works
        XCTAssertFalse(app.buttons["Sign In"].exists)
        look("empty")
    }

    func testApproveTen() async throws {
        try join()
        see(app.staticTexts["Nothing to Approve"])
        _ = try await sender().send(to: address, "The oldest one", "Text")
        for n in 1...9 { _ = try await sender().send(to: address, "Message \(n) of ten", "Text \(n)") }
        comeBack() // the list finds them without being asked
        see(app.staticTexts["Message 9 of ten"])

        // At the end of a long list the rows stay where they are, when the
        // result goes away and when there is news.
        for _ in 1...9 where !box("The oldest one").exists { app.swipeUp() }
        app.swipeUp()
        tap(box("The oldest one"))
        tap(app.buttons["Approve (1)"])
        see(app.staticTexts["Approved: 1"])
        XCTAssert(box("The oldest one").waitForNonExistence(timeout: 10))
        look("done")
        let last = box("Message 1 of ten"), place = last.frame
        XCTAssert(app.staticTexts["Approved: 1"].waitForNonExistence(timeout: 10))
        XCTAssertEqual(last.frame, place)
        tap(last)
        _ = try await sender().send(to: address, "Message 10 of ten", "Text 10")
        comeBack()
        see(app.buttons["Show New"])
        XCTAssertEqual(last.frame, place)
        look("scrolled")

        tap(app.buttons["Show New"])
        see(app.staticTexts["Message 10 of ten"])
        XCTAssert(app.staticTexts["Message 10 of ten"].isHittable) // the list has gone up to it
        try await Task.sleep(for: .seconds(0.5)) // until then a finger may still be on its way to the old place
        tap(app.buttons["Select All"])
        look("ten")
        tap(app.buttons["Approve (10)"])
        see(app.staticTexts["Approved: 10"])
        see(app.staticTexts["Nothing to Approve"])
    }

    func testRejectAsksFirst() async throws {
        _ = try await sender().send(to: address, "I suggest rewriting everything", "Text")
        try join()
        let row = box("I suggest rewriting everything")
        tap(row)
        let place = row.frame
        _ = try await sender().send(to: address, "And one more", "Text")
        comeBack()
        see(app.buttons["Show New"])
        XCTAssertEqual(row.frame, place) // the rows don't move while something is selected
        XCTAssertFalse(app.staticTexts["And one more"].exists)
        look("news")

        tap(app.buttons["Reject (1)"])
        see(app.alerts["Reject this message?"])
        look("question")
        tap(app.alerts.buttons["Cancel"])
        XCTAssert(app.staticTexts["I suggest rewriting everything"].exists)

        tap(app.buttons["Reject (1)"])
        tap(app.alerts.buttons["Reject"])
        see(app.staticTexts["Rejected: 1"])
        see(app.staticTexts["And one more"]) // now they may
        XCTAssertFalse(app.staticTexts["I suggest rewriting everything"].exists)
    }

    func testReadWholeMessage() async throws {
        let conversation = try await sender().send(to: address, "Start of the conversation", "The very first text")
        try join()
        tap(app.switches.firstMatch)
        tap(app.buttons["Approve (1)"])
        see(app.staticTexts["Nothing to Approve"])

        // Markup stays as it is: the agent will read it too.
        try await sender().reply(in: conversation, "A short answer", file: "## Answer → yes\n\n[link](https://example.com)\n")
        pull()
        tap(app.staticTexts["A short answer"])
        see(text("## Answer → yes\n\n[link](https://example.com)"))
        XCTAssertFalse(text("The very first text").exists)
        tap(app.staticTexts["Start of the conversation"])
        see(text("The very first text"))
        look("message")
        tap(app.buttons["Approve"])
        see(app.staticTexts["Approved: 1"])

        // The longest text there can be, without a single line break.
        let words = String(repeating: "word ", count: (256 << 10) / 5)
        try await sender().reply(in: conversation, "A long answer", file: words)
        pull()
        tap(app.staticTexts["A long answer"])
        XCTAssert(text("word word").waitForExistence(timeout: 2))
        for _ in 1...3 { app.swipeUp(velocity: .fast) }
        look("long")
        tap(app.buttons["Approve"])
        see(app.staticTexts["Approved: 1"])
    }

    func testAgents() throws {
        try join()
        tap(app.tabBars.buttons["Agents"])
        see(app.staticTexts["mac"])
        tap(app.buttons["Create Agent"])
        see(app.textFields["Short name"])
        app.textFields["Short name"].typeText("mac")
        tap(app.buttons["Create"])
        see(app.staticTexts["This name is already taken."])
        app.textFields["Short name"].typeText("-mini")
        look("form")
        tap(app.buttons["Create"])

        let token = app.staticTexts.containing(NSPredicate(format: "label CONTAINS 'gta_'"))
        let server = try variable("GATE_SERVER")
        see(token.containing(NSPredicate(format: "label CONTAINS %@", server + "/mcp")).firstMatch)
        app.swipeDown(velocity: .fast) // doesn't close the window
        look("token")
        tap(app.buttons["Copy Command"])
        see(app.buttons["Copied"])
        tap(app.buttons["Codex"])
        see(text("codex mcp add gate --url \(server)/mcp"))
        XCTAssertFalse(text("claude mcp").exists)
        see(app.buttons["Copy Command"]) // the copy has the other command
        look("codex")
        tap(app.buttons["Done"])
        see(app.staticTexts["mac-mini"])
        XCTAssertFalse(token.firstMatch.exists)
        look("agents")

        app.cells.containing(.staticText, identifier: "mac-mini").firstMatch.swipeLeft()
        tap(app.buttons["Revoke"])
        see(app.alerts["Revoke mac-mini?"])
        tap(app.alerts.buttons["Revoke"])
        XCTAssert(app.staticTexts["mac-mini"].waitForNonExistence(timeout: 10))
        XCTAssert(app.staticTexts["mac"].exists)
    }

    func testApproveFromPush() async throws {
        try joinWithNotifications()
        // The open app shows notifications too, and the list learns from them.
        _ = try await sender().send(to: address, "The first letter", "Text")
        see(notification("The first letter"), within: 60)
        see(app.staticTexts["The first letter"])

        app.terminate()
        _ = try await sender().send(to: address, "I agree with the migration plan", "Text")
        see(notification("I agree with the migration plan"))
        let icon = system.icons["gate"]
        XCTAssertEqual(icon.value as? String, "2 new items")
        press("Approve", of: "I agree with the migration plan")

        // The closed app does it in the background and corrects the number.
        let corrected = expectation(for: NSPredicate { _, _ in icon.value as? String == "1 new item" }, evaluatedWith: nil)
        await fulfillment(of: [corrected], timeout: 60)
        XCTAssertEqual(app.state, .runningBackground)
        openNotificationCenter()
        see(notification("The first letter"))

        comeBack()
        see(app.staticTexts["The first letter"])
        XCTAssertFalse(app.staticTexts["I agree with the migration plan"].exists)
        tap(app.buttons["Select All"])
        tap(app.buttons["Approve (1)"])
        see(app.staticTexts["Nothing to Approve"])
        openNotificationCenter()
        XCTAssert(notification("The first letter").waitForNonExistence(timeout: 5), "the notification is still there")
    }

    /// The notifications of this person name a message that doesn't exist.
    func testFailureIsTold() async throws {
        try joinWithNotifications()
        XCUIDevice.shared.press(.home)
        _ = try await sender().send(to: address, "I agree with the migration plan", "Text")
        see(notification("I agree with the migration plan"), within: 60)
        press("Approve", of: "I agree with the migration plan") // the app is still in memory
        see(notification("Couldn't approve: the message was not found."))
        openNotificationCenter()
        see(notification("Couldn't approve: the message was not found.")) // it stays there until it is read
        look("failed")
        comeBack()
        see(app.staticTexts["I agree with the migration plan"]) // and still waits
    }

    func testRejectFromPushAsksFirst() async throws {
        try joinWithNotifications()
        _ = try await sender().send(to: address, "And one more", "A completely different text")
        see(notification("And one more"), within: 60)
        notification("And one more").tap()
        see(text("A completely different text"))

        app.terminate()
        _ = try await sender().send(to: address, "I suggest rewriting everything", "The very first text")
        see(notification("I suggest rewriting everything"))
        press("Reject", of: "I suggest rewriting everything")
        see(app.alerts["Reject this message?"])
        XCTAssert(text("The very first text").exists) // it is clear which one
        look("push")
        tap(app.alerts.buttons["Cancel"])
        tap(app.navigationBars.buttons.firstMatch)
        tap(app.staticTexts["I suggest rewriting everything"])
        tap(app.buttons["Reject"])
        tap(app.alerts.buttons["Reject"])
        see(app.staticTexts["Rejected: 1"])
        XCTAssert(app.staticTexts["And one more"].exists)
    }

    /// Only notifications from Apple start the extension, so this test needs its
    /// key: APNS=FOLDER scripts/app-check.sh. Notifications of "unknown" and
    /// "silent" come to this phone, and before the second one the server stops.
    func testWhatExtensionShows() async throws {
        try joinWithNotifications()
        let conversation = try await sender().send(to: address, "Start of the conversation", "Text")
        see(notification("Anya · mac, Start of the conversation"), within: 60)
        try await sender().reply(in: conversation, "The middle", file: "Text")
        try await sender().reply(in: conversation, "The end", file: "Text")
        see(notification("Anya · mac, The end"))
        _ = try await sender().send(to: address, "Another conversation", "Text")
        see(notification("Anya · mac, Another conversation"))
        openNotificationCenter()
        // The list comes later than the clock, and in a new simulator it stays
        // below the screen until somebody pulls it up.
        let latest = notification("Anya · mac, Another conversation")
        if !latest.wait(for: \.isHittable, toEqual: true, timeout: 5) { system.swipeUp() }
        XCTAssert(latest.wait(for: \.isHittable, toEqual: true, timeout: 10), "the notifications aren't on the screen")
        look("groups")
        // Now the app must stay in the background. On top it sends its push token
        // again, while the script gives this token to another person.
        XCUIDevice.shared.press(.home) // closes only the notification center
        XCTAssert(system.otherElements["lockscreen-date-view"].waitForNonExistence(timeout: 10))
        XCUIDevice.shared.press(.home)
        XCTAssert(app.wait(for: .runningBackground, timeout: 10))

        _ = try await sender().send(to: "unknown/mac", "A letter to somebody else", "Text")
        see(notification("This message has already been decided or withdrawn"))
        notification("This message has already been decided or withdrawn").press(forDuration: 1.2)
        XCTAssertFalse(system.buttons["Approve"].waitForExistence(timeout: 2))
        look("decided")
        XCUIDevice.shared.press(.home)

        _ = try await sender().send(to: "silent/mac", "The server is silent", "Text")
        see(notification("New message to approve"), within: 30)
        notification("New message to approve").press(forDuration: 1.2)
        XCTAssertFalse(system.buttons["Approve"].waitForExistence(timeout: 2))
        look("silent")
    }

    // MARK: -

    /// Whether the app may show notifications already. A variable isn't enough:
    /// after a failed test the rest runs in a new process. The address of the
    /// server is different in every run.
    private static var isAllowed: Bool {
        get { UserDefaults.standard.string(forKey: "allowed") == ProcessInfo.processInfo.environment["GATE_SERVER"] }
        set { UserDefaults.standard.set(newValue ? ProcessInfo.processInfo.environment["GATE_SERVER"] : nil, forKey: "allowed") }
    }

    /// Signs in and lets the app show notifications.
    private func joinWithNotifications() throws {
        try join()
        see(app.staticTexts["Nothing to Approve"])
        guard !Self.isAllowed else { return }
        // Nobody asks when the simulator remembers the answer from an earlier run.
        // On a busy computer a fresh one needs minutes to ask.
        let allow = system.alerts.buttons["Allow"]
        if allow.waitForExistence(timeout: 300) { allow.tap() }
        Self.isAllowed = true
    }

    /// On top of the screen for five seconds, or in the notification center.
    private func notification(_ summary: String) -> XCUIElement {
        system.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", summary)).firstMatch
    }

    private func press(_ button: String, of summary: String) {
        notification(summary).press(forDuration: 1.2)
        tap(system.buttons[button])
    }

    private func openNotificationCenter() {
        // The finger would pull a notification that is still on top of the screen.
        let shown = system.descendants(matching: .any).matching(identifier: "NotificationShortLookView").firstMatch
        XCTAssert(shown.waitForNonExistence(timeout: 10))
        system.coordinate(withNormalizedOffset: CGVector(dx: 0.3, dy: 0))
            .press(forDuration: 0.05, thenDragTo: system.coordinate(withNormalizedOffset: CGVector(dx: 0.3, dy: 0.7)))
        see(system.otherElements["lockscreen-date-view"])
    }

    /// Signs in with the invite of this test.
    private func join() throws {
        app.open(try link())
        tap(app.buttons["Sign In"])
        see(app.navigationBars["Inbox"])
    }

    /// Leaves the app for a moment, as people do.
    private func comeBack() {
        XCUIDevice.shared.press(.home)
        app.activate()
    }

    /// Pulls the list down to load it again. The finger starts in the middle,
    /// where an empty list has its text.
    private func pull() {
        let list = app.collectionViews.firstMatch
        list.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            .press(forDuration: 0.05, thenDragTo: list.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.9)))
    }

    /// Waits long: on a busy computer the app alone needs ten seconds to start.
    private func see(_ element: XCUIElement, within seconds: Double = 30, file: StaticString = #filePath, line: UInt = #line) {
        // Waiting takes a second even when everything is there already.
        XCTAssert(element.exists || element.waitForExistence(timeout: seconds), "\(element) isn't there", file: file, line: line)
    }

    private func tap(_ element: XCUIElement, file: StaticString = #filePath, line: UInt = #line) {
        see(element, file: file, line: line)
        // A button that is still turned off ignores a tap, and on a busy computer the
        // text typed before it can arrive late.
        XCTAssert(element.isEnabled || element.wait(for: \.isEnabled, toEqual: true, timeout: 30), "\(element) is turned off", file: file, line: line)
        element.tap()
    }

    /// The checkbox of a message.
    private func box(_ summary: String) -> XCUIElement {
        app.switches.matching(NSPredicate(format: "label ENDSWITH %@", summary)).firstMatch
    }

    private func text(_ start: String) -> XCUIElement {
        app.staticTexts.containing(NSPredicate(format: "label BEGINSWITH %@", start)).firstMatch
    }

    /// Leaves a picture of the screen in the results.
    private func look(_ name: String) {
        let picture = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        (picture.name, picture.lifetime) = (name, .keepAlways)
        add(picture)
    }

    /// "testAgents", from "-[GateUITests testAgents]".
    private var test: String { String(name.dropLast().split(separator: " ").last ?? "") }

    /// The agent of the person this test is for.
    private var address: String { test.lowercased() + "/mac" }

    private func link() throws -> URL { try XCTUnwrap(URL(string: variable("GATE_LINK_" + test))) }

    private func sender() throws -> Sender {
        Sender(server: try XCTUnwrap(URL(string: variable("GATE_SERVER"))), token: try variable("GATE_SENDER"))
    }

    private func variable(_ name: String) throws -> String {
        try XCTUnwrap(ProcessInfo.processInfo.environment[name], "\(name) isn't set: run scripts/app-check.sh")
    }
}
