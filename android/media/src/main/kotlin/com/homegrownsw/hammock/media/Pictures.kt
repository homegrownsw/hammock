package com.homegrownsw.hammock.media

import android.graphics.Bitmap
import android.graphics.BitmapFactory

/**
 * The inSampleSize for a [width]×[height] picture fitted into a [boxWidth]×[boxHeight]
 * view: the largest power of two that still leaves it at least as big as it's shown.
 * 1 while the view's size isn't known.
 */
internal fun sampleSize(width: Int, height: Int, boxWidth: Int, boxHeight: Int): Int {
    if (width <= 0 || height <= 0 || boxWidth <= 0 || boxHeight <= 0) return 1
    val shown = minOf(boxWidth.toFloat() / width, boxHeight.toFloat() / height)
    var s = 1
    while (shown * s * 2 <= 1f) s *= 2
    return s
}

/** A JPEG or PNG decoded at about the size a [boxWidth]×[boxHeight] view shows it, not its own. Null if it isn't one. */
internal fun decodeFitting(data: ByteArray, boxWidth: Int, boxHeight: Int): Bitmap? {
    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeByteArray(data, 0, data.size, bounds)
    val sample = sampleSize(bounds.outWidth, bounds.outHeight, boxWidth, boxHeight)
    return BitmapFactory.decodeByteArray(data, 0, data.size, BitmapFactory.Options().apply { inSampleSize = sample })
}
