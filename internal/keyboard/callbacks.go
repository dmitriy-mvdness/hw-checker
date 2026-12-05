// callbacks.go — единый источник callback-данных для inline-кнопок.
package keyboard

import "strconv"

// Точные callback-данные: полное совпадение с ключом callbackRoutes.
const (
	CbAuthMenu      = "auth_menu"
	CbUserAuth      = "user_auth"
	CbRequestCode   = "request_code"
	CbMainMenu      = "main_menu"
	CbProfile       = "profile"
	CbLogout        = "logout"
	CbLogoutConfirm = "logout_confirm"
	CbHomework      = "homework"
	CbSupport       = "support"
	CbSupportTech   = "support_tech"
	CbSupportHelp   = "support_help"
	CbMySubmissions = "my_submissions"
	CbNews          = "news"
	CbCancelResume  = "cancel_resume"

	CbIgnore = "ignore"

	// Reg-флоу (анкета «Запрос кода»).
	CbRegConfirm = "reg_confirm"
	CbRegCancel  = "reg_cancel"
)

// Префиксные callback-данные.
const (
	PrefixSubject   = "subject:"
	PrefixTheme     = "theme:"
	PrefixSupport   = "support:"
	PrefixResume    = "resume:"
	PrefixMySubPage = "mysub_page:"

	// Reg-флоу.
	PrefixRegGroupPick = "reg_group_pick:"
	PrefixRegGroupPage = "reg_group_page:"
)

// BackCallbackPrefix — префикс callback-данных для кнопки «Назад».
const BackCallbackPrefix = "back:"

// CallbackSubject — callback-данные кнопки предмета.
func CallbackSubject(code int64, page int) string {
	return PrefixSubject + strconv.FormatInt(code, 10) + ":" + strconv.Itoa(page)
}

// CallbackTheme — callback-данные кнопки темы.
func CallbackTheme(code string) string {
	return PrefixTheme + code
}

// CallbackSupportReason — callback-данные кнопки причины обращения.
func CallbackSupportReason(reason string) string {
	return PrefixSupport + reason
}

// CallbackResume — callback-данные «Продолжить сдачу».
func CallbackResume(themeCode string) string {
	return PrefixResume + themeCode
}

// CallbackRegGroupPick — callback-данные выбора группы в анкете.
func CallbackRegGroupPick(name string) string {
	return PrefixRegGroupPick + name
}

// CallbackRegGroupPage — callback-данные страницы групп.
func CallbackRegGroupPage(page int) string {
	return PrefixRegGroupPage + strconv.Itoa(page)
}

// CallbackMySubPage — callback_data страницы экрана «Мои сдачи».
func CallbackMySubPage(page int) string {
	return PrefixMySubPage + strconv.Itoa(page)
}
