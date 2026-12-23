import Testing
@testable import DockmoorUI

struct TabCyclerTests {
    @Test func clampsAndHandlesEmpty() {
        #expect(TabCycler.clampedIndex(0, count: 0) == nil)
        #expect(TabCycler.clampedIndex(-3, count: 3) == 0)
        #expect(TabCycler.clampedIndex(2, count: 3) == 2)
        #expect(TabCycler.clampedIndex(9, count: 3) == 2)
    }

    @Test func wrapsNextAndPrevious() {
        #expect(TabCycler.nextIndex(current: nil, count: 3) == 0)
        #expect(TabCycler.nextIndex(current: 0, count: 3) == 1)
        #expect(TabCycler.nextIndex(current: 2, count: 3) == 0)
        #expect(TabCycler.previousIndex(current: nil, count: 3) == 2)
        #expect(TabCycler.previousIndex(current: 0, count: 3) == 2)
        #expect(TabCycler.previousIndex(current: 1, count: 3) == 0)
        #expect(TabCycler.nextIndex(current: 0, count: 0) == nil)
        #expect(TabCycler.previousIndex(current: 0, count: 0) == nil)
    }
}
