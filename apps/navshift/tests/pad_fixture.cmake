file(SHA256 "${FIXTURE}" digest)
get_filename_component(folder "${FIXTURE}" DIRECTORY)
execute_process(COMMAND "${RUNNER}" "${digest}" WORKING_DIRECTORY "${folder}" COMMAND_ERROR_IS_FATAL ANY)
