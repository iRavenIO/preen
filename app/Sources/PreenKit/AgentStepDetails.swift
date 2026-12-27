/// What the sheet with the details of one step reads and does. The page of a session and the page Log each give
/// their own, so that Previous and Next walk through the list the person came from.
@MainActor
public protocol AgentStepDetails: AnyObject {
    var detail: AgentLogStepDetail? { get }
    var detailFailure: String? { get }
    /// An older step can be chosen.
    var hasPreviousStep: Bool { get }
    /// A newer step can be chosen.
    var hasNextStep: Bool { get }
    func selectPrevious() async
    func selectNext() async
    func closeDetail()
}
