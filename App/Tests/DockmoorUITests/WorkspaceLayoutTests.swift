import Testing
@testable import DockmoorUI

@Suite("工作区布局与面板宽度")
struct WorkspaceLayoutTests {
    @Test("默认宽度与夹取范围")
    @MainActor
    func defaultsAndClamping() {
        let layout = WorkspaceLayout()
        #expect(layout.sidebarWidth == 260)
        #expect(layout.rightPanelWidth == 340)
        #expect(layout.isRightPanelVisible)

        let tooWide = WorkspaceLayout(rightPanelWidth: 999)
        #expect(tooWide.rightPanelWidth == 520)
        let tooNarrow = WorkspaceLayout(rightPanelWidth: 10)
        #expect(tooNarrow.rightPanelWidth == 300)
    }

    @Test("右侧面板拖动方向、夹取与设置同步")
    @MainActor
    func rightPanelResizeAndSet() {
        let layout = WorkspaceLayout()
        // 分隔条向左拖动（deltaX < 0）会增宽右侧面板。
        layout.resizeRightPanel(by: -80)
        #expect(layout.rightPanelWidth == 420)
        // 向右拖动收窄，但不会低于最小值。
        layout.resizeRightPanel(by: 500)
        #expect(layout.rightPanelWidth == 300)
        // 向左拖动增宽，但不会超过最大值。
        layout.resizeRightPanel(by: -900)
        #expect(layout.rightPanelWidth == 520)

        layout.setRightPanelWidth(380)
        #expect(layout.rightPanelWidth == 380)
        layout.setRightPanelWidth(50)
        #expect(layout.rightPanelWidth == 300)
        layout.setRightPanelWidth(999)
        #expect(layout.rightPanelWidth == 520)
    }
}
