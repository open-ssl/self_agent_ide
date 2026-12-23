import Foundation

func fail(_ msg: String) -> Never {
    FileHandle.standardError.write((msg + "\n").data(using: .utf8)!)
    exit(1)
}

#if canImport(FoundationModels)
import FoundationModels

let input = String(data: FileHandle.standardInput.readDataToEndOfFile(), encoding: .utf8) ?? ""
let prompt = input.trimmingCharacters(in: .whitespacesAndNewlines)
if prompt.isEmpty { fail("ai-helper: empty prompt on stdin") }

switch SystemLanguageModel.default.availability {
case .available:
    break
case .unavailable(let reason):
    fail("ai-helper: Apple Intelligence model unavailable: \(reason)")
}

do {
    let session = LanguageModelSession()
    let response = try await session.respond(to: prompt)
    print(response.content)
} catch {
    fail("ai-helper: \(error)")
}
#else
fail("ai-helper: FoundationModels is not available in this SDK (requires macOS 26+ / Xcode 26+)")
#endif
