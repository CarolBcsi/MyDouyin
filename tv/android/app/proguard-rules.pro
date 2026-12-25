# JNI entry points of libmydouyin_core.so are looked up by name.
-keep class dev.margbug.mydouyin.tv.core.CoreBridge { *; }

# Downloaded DEX plugins link against these exact class and method names.
-keep class com.github.catvod.** { *; }
# Those without an okhttp of their own use the app's, by its real names.
-keep class okhttp3.** { *; }
-keep class okio.** { *; }
