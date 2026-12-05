# Gson reads and writes these by reflection: keep their names and fields.
-keep class com.kabusim.app.data.** { *; }
-keep class com.kabusim.app.ui.OrderDraft { *; }
-keep class com.kabusim.app.ui.TransferDraft { *; }
# Generic field types (List<Foo>) need their signatures to deserialise as Foo.
-keepattributes Signature, InnerClasses, EnclosingMethod, *Annotation*
