import Testing

@testable import PreenFilterCore

private func record(_ n: Int, host: String? = nil) -> FlowRecord {
    var f = flow(port: UInt16(n % 60000))
    f.host = host
    return FlowRecord(f, blocked: false, by: nil, time: Int64(n))
}

@Suite struct FlowRecordsTests {
    @Test func limitAndDropped() {
        var r = FlowRecords()
        for i in 0..<recordsMaxWaiting { r.add(record(i)) }
        #expect(r.dropped == 0)
        r.add(record(recordsMaxWaiting))
        #expect(r.dropped == 1 && r.waiting == recordsMaxWaiting)
        let batch = r.nextBatch()!
        #expect(batch.dropped == 1 && r.dropped == 0)
        // What is out still counts.
        r.add(record(1))
        #expect(r.dropped == 1)
        r.confirm(batch.id)
        r.add(record(1))
        #expect(r.dropped == 1)
    }

    @Test func batchesInOrder() {
        var r = FlowRecords()
        for i in 0..<450 { r.add(record(i)) }
        var times: [Int64] = []
        while let batch = r.nextBatch() {
            #expect(batch.records.count <= recordsMaxBatch)
            #expect(r.nextBatch() == nil)
            #expect(r.unconfirmed == batch)
            r.confirm(batch.id + 1)
            #expect(r.unconfirmed == batch)
            times += batch.records.map(\.time)
            r.confirm(batch.id)
        }
        #expect(times == (0..<450).map(Int64.init))
    }

    @Test func batchFitsTheMessage() {
        var r = FlowRecords()
        let long = String(repeating: "\"", count: 253)
        for i in 0..<300 { r.add(record(i, host: long)) }
        var total = 0
        while let batch = r.nextBatch() {
            #expect(FilterRequest.records(batch).encoded().count <= filterMaxMessage)
            #expect(!batch.records.isEmpty && batch.records.count < recordsMaxBatch)
            total += batch.records.count
            r.confirm(batch.id)
        }
        #expect(total == 300)
    }
}
