# GuiZhi Android ProGuard / R8 rules
-keepattributes *Annotation*, Signature, InnerClasses, EnclosingMethod, RuntimeVisibleAnnotations

# Core protocol & sync models
-keep class com.guizhi.core.model.** { *; }

# Room lightweight SQL projection DTOs
-keep class com.guizhi.core.database.*Row { <init>(...); *; }

# Kotlinx Serialization
-keepclassmembers class kotlinx.serialization.json.** {
    *** Companion;
}
-keepclasseswithmembers class kotlinx.serialization.json.** {
    kotlinx.serialization.KSerializer serializer(...);
}
-keep,includedescriptorclasses class com.guizhi.**$$serializer { *; }
-keepclassmembers class com.guizhi.** {
    *** Companion;
}
-keepclasseswithmembers class com.guizhi.** {
    kotlinx.serialization.KSerializer serializer(...);
}
