package desktop

import "github.com/ebitengine/purego/objc"

func preferredLanguages() []string {
	array := objc.ID(objc.GetClass("NSLocale")).Send(objc.RegisterName("preferredLanguages"))
	count := array.Send(objc.RegisterName("count"))
	var languages []string
	for i := objc.ID(0); i < count; i++ {
		value := array.Send(objc.RegisterName("objectAtIndex:"), i)
		languages = append(languages, objc.Send[string](value, objc.RegisterName("UTF8String")))
	}
	return languages
}
