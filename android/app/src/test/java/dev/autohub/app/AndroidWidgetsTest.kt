package dev.autohub.app

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class AndroidWidgetsTest {
    @Test fun containerRequiresBothPackageAndClass() {
        check(!validWidgetSelector(mapOf("className" to "View")))
        check(!validWidgetSelector(mapOf("packageName" to "dev.example")))
        check(validWidgetSelector(mapOf("className" to "View", "packageName" to "dev.example")))
        check(validWidgetSelector(mapOf("text" to "登录")))
    }

    @Test fun identicalResourceIdsRequireExactTextOrRegion() {
        val display = ScreenGeometry(1080, 2400, 0)
        val image = CoordinateFrame(720, 1600)
        val first = AndroidWidget(mapOf("resourceId" to "example:id/open", "text" to " 详情 "), CoordinateBox(90, 150, 150, 60), 3)
        val second = first.copy(attributes = first.attributes + ("text" to "设置"), bounds = CoordinateBox(90, 300, 150, 60))
        val widgets = listOf(first, second)
        val id = mapOf("resourceId" to "example:id/open")
        assertEquals(2, matchingWidgetBoxes(widgets, id, display, image, image.area).size)
        assertEquals(listOf(CoordinateBox(60, 100, 100, 40)),
            matchingWidgetBoxes(widgets, id + ("text" to " 详情 "), display, image, image.area))
        assertTrue(matchingWidgetBoxes(widgets, id + ("text" to "详情"), display, image, image.area).isEmpty())
        val roi = CoordinateBox(100, 110, 50, 24)
        assertEquals(listOf(CoordinateBox(60, 100, 100, 40)), matchingWidgetBoxes(widgets, id, display, image, roi))
    }

    @Test fun boundsScaleToLandscapeImageAndRetainEdgePixels() {
        assertEquals(CoordinateBox(1599, 719, 1, 1), widgetBoundsInImage(CoordinateBox(2399, 1079, 1, 1),
            ScreenGeometry(2400, 1080, 1), CoordinateFrame(1600, 720)))
    }
}
