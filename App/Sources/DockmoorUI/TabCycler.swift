import Foundation

/// 标签页键盘切换的索引计算：纯函数，便于单元测试并避免越界选择。
public enum TabCycler {
    /// 把任意整数索引夹取到有效标签范围；标签为空时返回 nil。
    public static func clampedIndex(_ index: Int, count: Int) -> Int? {
        guard count > 0 else { return nil }
        return min(max(index, 0), count - 1)
    }

    /// 下一个标签索引（到末尾后回到第一个）；当前无选择时从第一个开始。
    public static func nextIndex(current: Int?, count: Int) -> Int? {
        guard count > 0 else { return nil }
        guard let current, let clamped = clampedIndex(current, count: count) else { return 0 }
        return (clamped + 1) % count
    }

    /// 上一个标签索引（到开头后回到最后一个）；当前无选择时从最后一个开始。
    public static func previousIndex(current: Int?, count: Int) -> Int? {
        guard count > 0 else { return nil }
        guard let current, let clamped = clampedIndex(current, count: count) else { return count - 1 }
        return (clamped - 1 + count) % count
    }
}
