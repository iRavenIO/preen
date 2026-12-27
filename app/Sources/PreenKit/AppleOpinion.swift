import Foundation
#if canImport(FoundationModels)
import FoundationModels
#endif

/// The system's language model on this Mac, and only that one: no tools, no adapter, a new session for each part.
/// Below macOS 26 it is not there.
public struct AppleOpinion: AgentsOpinionSource {
    public init() {}

    public func availability() -> AgentsOpinionAvailability {
        #if canImport(FoundationModels)
        if #available(macOS 26.0, *) {
            switch SystemLanguageModel.default.availability {
            case .available: return .ready
            case .unavailable(.appleIntelligenceNotEnabled): return .turnedOff
            case .unavailable(.modelNotReady): return .loading
            default: return .notSupported
            }
        }
        #endif
        return .notSupported
    }

    public func ask(_ part: String, lines: Int) async throws -> AgentsOpinionAnswer {
        #if canImport(FoundationModels)
        if #available(macOS 26.0, *) { return try await Self.respond(part, lines: lines) }
        #endif
        throw AgentsOpinionFailure.noAnswer
    }

    #if canImport(FoundationModels)
    @available(macOS 26.0, *)
    private static func respond(_ part: String, lines: Int) async throws -> AgentsOpinionAnswer {
        // The schema is built by hand: the command line tools have no macro plugin for this framework.
        let schema = try GenerationSchema(root: DynamicGenerationSchema(name: "Answer", properties: [
            .init(name: "flagged", schema: DynamicGenerationSchema(type: Bool.self)),
            .init(name: "line", schema: DynamicGenerationSchema(type: Int.self)),
        ]), dependencies: [])
        let session = LanguageModelSession(model: SystemLanguageModel(useCase: .general), tools: [],
                                           instructions: AgentsOpinionPrompt.instructions)
        do {
            let answer = try await session.respond(to: AgentsOpinionPrompt.make(part), schema: schema,
                                                   options: GenerationOptions(sampling: .greedy,
                                                                              maximumResponseTokens: 40))
            return try AgentsOpinionPrompt.answer(flagged: answer.content.value(Bool.self, forProperty: "flagged"),
                                                  line: answer.content.value(Int.self, forProperty: "line"),
                                                  lines: lines)
        } catch LanguageModelSession.GenerationError.exceededContextWindowSize {
            throw AgentsOpinionFailure.tooLong
        } catch {
            // A refusal, the guardrail, a wrong form: all the same to the person.
            throw AgentsOpinionFailure.noAnswer
        }
    }
    #endif
}
