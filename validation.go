package siesta

import (
	"net/http"
	"reflect"
)

// Validator can be implemented by request structs to perform semantic validation.
// Validate runs once after successful transport binding.
type Validator interface {
	Validate() error
}

func validate(request reflect.Value) *ProblemDetails {
	validator, ok := request.Interface().(Validator)
	if !ok {
		return nil
	}
	err := validator.Validate()
	if err == nil {
		return nil
	}
	var details ProblemDetails
	if isTypedNil(err) {
		details = problem(http.StatusBadRequest, "", nil)
	} else if typed, ok := typedError(err); ok {
		details = problem(http.StatusBadRequest, typed.Message, typed.Errors)
	} else {
		details = problem(http.StatusBadRequest, err.Error(), nil)
	}
	return &details
}
