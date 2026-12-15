import Foundation
import Testing
@testable import EntKit

@Suite struct LoginFieldTests {
    @Test func decodesTheFieldsClaudeAskedFor() throws {
        let json = #"{"id":"lr_1","site":"bank.test","state":"asking","fields":[{"name":"customer_number","label":"Customer number","kind":"text","hint":"On your card"},{"name":"pin","label":"PIN","kind":"secret"}]}"#
        let request = try JSON.decoder().decode(SiteLoginRequest.self, from: Data(json.utf8))
        #expect(request.formFields.map(\.name) == ["customer_number", "pin"])
        #expect(request.formFields[1].isHidden)
        #expect(request.formFields[0].helpText == "On your card")
        #expect(request.formTitle == "Customer number and PIN")
    }

    @Test func requestsFromOlderServersAskForUsernameAndPassword() throws {
        let request = try JSON.decoder().decode(SiteLoginRequest.self, from: Data(#"{"id":"lr_1","site":"x.test","state":"asking"}"#.utf8))
        #expect(request.formFields == LoginField.defaults)
        #expect(request.formTitle == "Username and Password")
        #expect(request.formFields[2].startsCollapsed)
    }

    @Test func requiredFieldsMustBeFilled() {
        let fields = [LoginField(name: "email", label: "Email", kind: "text"), LoginField(name: "pin", label: "PIN", kind: "secret"), LoginField(name: "totp", label: "2FA secret", kind: "totp", optional: true)]
        #expect(LoginField.missing(fields, ["email": "  "])?.name == "email")
        #expect(LoginField.missing(fields, ["email": "a@b.test"])?.name == "pin")
        #expect(LoginField.missing(fields, ["email": "a@b.test", "pin": " 12 "]) == nil)
        #expect(LoginField.cleaned(fields, ["email": " a@b.test ", "pin": " 12 ", "totp": ""]) == ["email": "a@b.test", "pin": " 12 "])
    }

    @Test func answerSendsTheValuesByName() throws {
        let data = try JSONEncoder().encode(SiteLoginAnswer.fields(["pin": "4711"], save: true))
        let object = try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        #expect(object["action"] as? String == "password")
        #expect(object["values"] as? [String: String] == ["pin": "4711"])
        #expect(object["username"] == nil)
    }

    @Test func savedLoginWithoutUsernameIsNamedByItsFields() throws {
        let json = #"[{"id":"lg_1","site":"router.test","username":"","hasTotp":false,"fields":[{"name":"password","label":"Password","kind":"secret"}],"filled":["password"]},{"id":"lg_2","site":"a.test","username":"me@a.test","hasTotp":true}]"#
        let logins = try JSON.decoder().decode([SavedLogin].self, from: Data(json.utf8))
        #expect(logins[0].account == "Password")
        #expect(logins[1].account == "me@a.test")
    }

    @Test func aSavedLoginServesEverySiteItSignsInOn() throws {
        let json = #"[{"id":"lg_1","site":"outlook.com","domains":["outlook.com","outlook.live.com","login.live.com"]},{"id":"lg_2","site":"intranet.test","otherSites":["sso.test"]}]"#
        let logins = try JSON.decoder().decode([SavedLogin].self, from: Data(json.utf8))
        var request = SiteLoginRequest(id: "lr_1", sandboxId: "sb", site: "https://outlook.live.com/mail/0/", state: .asking)
        #expect(logins[0].serves(request))
        #expect(!logins[1].serves(request))
        request.site = "login.sso.test"
        #expect(logins[1].serves(request))
        request.site = "github.com"
        request.domains = ["github.com"]
        #expect(!logins[0].serves(request))
    }
}
