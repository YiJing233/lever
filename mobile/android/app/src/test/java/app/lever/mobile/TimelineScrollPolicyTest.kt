package app.lever.mobile

import app.lever.mobile.ui.chat.TimelineFollowTracker
import app.lever.mobile.ui.chat.TimelineScrollPolicy
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class TimelineScrollPolicyTest {
    private fun newTracker() = TimelineFollowTracker(
        pinThresholdPx = 60,
        flushTolerancePx = 6,
        intentTravelPx = 12f,
    )

    @Test
    fun slow120HzUpwardDragUnpinsAcrossFrames() {
        val tracker = newTracker()
        var pinned = true
        repeat(4) {
            // 2.5px per frame (< old 4px single-frame threshold)
            pinned = tracker.onUserScrollDelta(availableY = 2.5f, isScrollable = true, currentlyPinned = pinned)
        }
        assertTrue("Small jitter under 12px should keep pin", pinned)

        pinned = tracker.onUserScrollDelta(availableY = 2.5f, isScrollable = true, currentlyPinned = pinned)
        assertFalse("Cumulative 12.5px upward drag must unpin", pinned)
        assertEquals(TimelineScrollPolicy.UserScrollIntent.AwayFromBottom, tracker.intent)
    }

    @Test
    fun doesNotRepinWhenStoppingNearBottomAfterUpwardDrag() {
        val tracker = newTracker()
        var pinned = tracker.onUserScrollDelta(availableY = 20f, isScrollable = true, currentlyPinned = true)
        assertFalse(pinned)

        // Still dragging near bottom (30px <= 60px threshold)
        pinned = tracker.onScrollPositionUpdated(
            isScrollable = true,
            isLastItemVisible = true,
            distanceFromBottomPx = 30,
            isUserDragging = true,
            isScrollInProgress = true,
            currentlyPinned = pinned,
        )
        assertFalse(pinned)

        // Finger lifts at 30px from bottom
        pinned = tracker.onScrollPositionUpdated(
            isScrollable = true,
            isLastItemVisible = true,
            distanceFromBottomPx = 30,
            isUserDragging = false,
            isScrollInProgress = false,
            currentlyPinned = pinned,
        )
        assertFalse(pinned)
        tracker.reset()

        // Subsequent streaming chunk while idle stays unpinned
        pinned = tracker.onScrollPositionUpdated(
            isScrollable = true,
            isLastItemVisible = true,
            distanceFromBottomPx = 54,
            isUserDragging = false,
            isScrollInProgress = false,
            currentlyPinned = pinned,
        )
        assertFalse(pinned)
    }

    @Test
    fun upwardFlingFromFlushBottomDoesNotFlickerPinnedOnFirstFrame() {
        val tracker = newTracker()
        var pinned = tracker.onUserFlingVelocity(velocityY = 600f, isScrollable = true, currentlyPinned = true)
        assertFalse(pinned)

        pinned = tracker.onScrollPositionUpdated(
            isScrollable = true,
            isLastItemVisible = true,
            distanceFromBottomPx = 0,
            isUserDragging = false,
            isScrollInProgress = true,
            currentlyPinned = pinned,
        )
        assertFalse(pinned)
    }

    @Test
    fun largeStreamingGrowthWhileIdlePreservesBottomPin() {
        val tracker = newTracker()
        // Last item pushed completely below viewport by a huge streaming code block
        val pinned = tracker.onScrollPositionUpdated(
            isScrollable = true,
            isLastItemVisible = false,
            distanceFromBottomPx = Int.MAX_VALUE,
            isUserDragging = false,
            isScrollInProgress = false,
            currentlyPinned = true,
        )
        assertTrue(pinned)

        // Moderate streaming chunk (> pinThresholdPx) while idle also stays pinned
        val pinnedAfterChunk = tracker.onScrollPositionUpdated(
            isScrollable = true,
            isLastItemVisible = true,
            distanceFromBottomPx = 180,
            isUserDragging = false,
            isScrollInProgress = false,
            currentlyPinned = true,
        )
        assertTrue(pinnedAfterChunk)
    }

    @Test
    fun scrollingBackDownIntoThresholdRepins() {
        val tracker = newTracker()
        var pinned = false
        pinned = tracker.onUserScrollDelta(availableY = -20f, isScrollable = true, currentlyPinned = pinned)
        assertEquals(TimelineScrollPolicy.UserScrollIntent.TowardBottom, tracker.intent)

        // Still far from bottom
        pinned = tracker.onScrollPositionUpdated(
            isScrollable = true,
            isLastItemVisible = true,
            distanceFromBottomPx = 120,
            isUserDragging = true,
            isScrollInProgress = true,
            currentlyPinned = pinned,
        )
        assertFalse(pinned)

        // Enters bottom pin threshold while moving downward
        pinned = tracker.onScrollPositionUpdated(
            isScrollable = true,
            isLastItemVisible = true,
            distanceFromBottomPx = 40,
            isUserDragging = true,
            isScrollInProgress = true,
            currentlyPinned = pinned,
        )
        assertTrue(pinned)
    }

    @Test
    fun nonScrollableShortConversationStaysPinned() {
        val tracker = newTracker()
        val pinnedAfterDrag = tracker.onUserScrollDelta(availableY = 40f, isScrollable = false, currentlyPinned = true)
        assertTrue(pinnedAfterDrag)
        val pinnedAfterLayout = tracker.onScrollPositionUpdated(
            isScrollable = false,
            isLastItemVisible = true,
            distanceFromBottomPx = 0,
            isUserDragging = false,
            isScrollInProgress = false,
            currentlyPinned = false,
        )
        assertTrue(pinnedAfterLayout)
    }

    @Test
    fun tinyNeutralWobbleWhileUnpinnedNearBottomStaysUnpinned() {
        val tracker = newTracker()
        val pinned = tracker.onScrollPositionUpdated(
            isScrollable = true,
            isLastItemVisible = true,
            distanceFromBottomPx = 30,
            isUserDragging = false,
            isScrollInProgress = false,
            currentlyPinned = false,
        )
        assertFalse(pinned)
    }
}
